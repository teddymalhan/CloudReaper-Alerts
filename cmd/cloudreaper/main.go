// Command cloudreaper installs and operates the AWS-native CloudReaper stack.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	cfn "github.com/teddymalhan/CloudReaper-Alerts/internal/cloudformation"
	"github.com/teddymalhan/CloudReaper-Alerts/internal/onboarding"
)

var version = "dev"

const (
	projectName = "cloudreaper"
	repoOwner   = "teddymalhan"
	repoName    = "CloudReaper-Alerts"
)

type artifact struct {
	name string
	path string
	key  string
}

func main() {
	log.SetFlags(0)
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	var err error
	switch os.Args[1] {
	case "onboard":
		err = onboard(ctx, os.Args[2:])
	case "install":
		err = install(ctx, os.Args[2:])
	case "status":
		err = status(ctx, os.Args[2:])
	case "scan-now":
		err = invokeScan(ctx, os.Args[2:], false)
	case "test-alert":
		err = invokeScan(ctx, os.Args[2:], true)
	case "uninstall":
		err = uninstall(ctx, os.Args[2:])
	case "version":
		fmt.Println(version)
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		log.Fatal(err)
	}
}

type installOptions struct {
	region            string
	stackName         string
	slackBotToken     string
	slackChannelID    string
	schedule          string
	realtime          bool
	lambdaArch        string
	release           string
	bucket            string
	scannerZip        string
	notifierZip       string
	reactorZip        string
	initialScan       bool
	endpointURL       string
	lambdaEndpointURL string
}

func install(ctx context.Context, args []string) error {
	options, err := parseInstallOptions(args)
	if err != nil {
		return err
	}
	return installWithOptions(ctx, options)
}

func parseInstallOptions(args []string) (installOptions, error) {
	options := installOptions{}
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&options.region, "region", envOr("AWS_REGION", "us-east-1"), "AWS region to deploy into")
	fs.StringVar(&options.stackName, "stack-name", "cloudreaper-alerts", "CloudFormation stack name")
	fs.StringVar(&options.slackBotToken, "slack-bot-token", os.Getenv("SLACK_BOT_TOKEN"), "Slack bot token")
	fs.StringVar(&options.slackChannelID, "slack-channel-id", os.Getenv("SLACK_CHANNEL_ID"), "Slack channel ID")
	fs.StringVar(&options.schedule, "schedule", "rate(15 minutes)", "EventBridge schedule expression")
	fs.BoolVar(&options.realtime, "realtime", true, "enable CloudTrail/EventBridge near-real-time alerts")
	fs.StringVar(&options.lambdaArch, "lambda-arch", defaultLambdaArch(), "Lambda architecture: x86_64 or arm64")
	fs.StringVar(&options.release, "release", defaultRelease(), "GitHub release tag to download Lambda assets from")
	fs.StringVar(&options.bucket, "artifact-bucket", "", "S3 bucket for Lambda zips; default cloudreaper-alerts-<account>-<region>")
	fs.StringVar(&options.scannerZip, "scanner-zip", "", "local scanner Lambda zip instead of downloading release asset")
	fs.StringVar(&options.notifierZip, "notifier-zip", "", "local notifier Lambda zip instead of downloading release asset")
	fs.StringVar(&options.reactorZip, "reactor-zip", "", "local reactor Lambda zip instead of downloading release asset")
	fs.BoolVar(&options.initialScan, "initial-scan", true, "invoke scanner after deploy and send a clean test alert if no orphans are found")
	fs.StringVar(&options.endpointURL, "endpoint-url", os.Getenv("AWS_ENDPOINT_URL"), "AWS endpoint override (Floci/LocalStack)")
	fs.StringVar(&options.lambdaEndpointURL, "lambda-endpoint-url", os.Getenv("AWS_LAMBDA_ENDPOINT_URL"), "AWS endpoint available from Lambda containers")
	if err := fs.Parse(args); err != nil {
		return installOptions{}, err
	}
	if options.slackBotToken == "" || options.slackChannelID == "" {
		return installOptions{}, fmt.Errorf("--slack-bot-token and --slack-channel-id are required (or set SLACK_BOT_TOKEN and SLACK_CHANNEL_ID)")
	}
	if options.lambdaArch != "x86_64" && options.lambdaArch != "arm64" {
		return installOptions{}, fmt.Errorf("--lambda-arch must be x86_64 or arm64")
	}
	if options.lambdaEndpointURL != "" && options.endpointURL == "" {
		return installOptions{}, fmt.Errorf("--lambda-endpoint-url requires --endpoint-url")
	}
	return options, nil
}

func installWithOptions(ctx context.Context, options installOptions) error {
	cfg, err := loadConfigWithEndpoint(ctx, options.region, options.endpointURL)
	if err != nil {
		return err
	}
	accountID, err := currentAccountID(ctx, cfg)
	if err != nil {
		return fmt.Errorf("resolve AWS account: %w", err)
	}
	if options.bucket == "" {
		options.bucket = fmt.Sprintf("cloudreaper-alerts-%s-%s", accountID, options.region)
	}

	artifacts, err := prepareArtifacts(ctx, options.release, options.lambdaArch, options.scannerZip, options.notifierZip, options.reactorZip)
	if err != nil {
		return err
	}
	if err := ensureBucket(ctx, cfg, options.bucket, options.region); err != nil {
		return err
	}
	if err := uploadArtifacts(ctx, cfg, options.bucket, artifacts); err != nil {
		return err
	}

	params := map[string]string{
		"ProjectName":        projectName,
		"SlackBotToken":      options.slackBotToken,
		"SlackChannelId":     options.slackChannelID,
		"ScanSchedule":       options.schedule,
		"EnableRealtime":     fmt.Sprintf("%t", options.realtime),
		"LambdaArchitecture": options.lambdaArch,
		"ScannerS3Bucket":    options.bucket,
		"ScannerS3Key":       artifacts["scanner"].key,
		"NotifierS3Bucket":   options.bucket,
		"NotifierS3Key":      artifacts["notifier"].key,
		"ReactorS3Bucket":    options.bucket,
		"ReactorS3Key":       artifacts["reactor"].key,
		"AWSEndpointURL":     options.lambdaEndpointURL,
	}
	if err := deployStack(ctx, cfg, options.stackName, params); err != nil {
		return err
	}
	outs, err := stackOutputs(ctx, cfg, options.stackName)
	if err != nil {
		return err
	}
	fmt.Printf("CloudReaper installed in %s account %s.\n", options.region, accountID)
	printOutputs(outs)
	if options.initialScan {
		return invokeScanner(ctx, cfg, outs["ScannerFunctionName"], true)
	}
	return nil
}

type onboardingAWSResolver struct {
	endpointURL string
}

func (resolver onboardingAWSResolver) AccountID(ctx context.Context) (string, error) {
	cfg, err := loadConfigWithEndpoint(ctx, envOr("AWS_REGION", "us-east-1"), resolver.endpointURL)
	if err != nil {
		return "", err
	}
	return currentAccountID(ctx, cfg)
}

func (resolver onboardingAWSResolver) Regions(ctx context.Context) ([]string, error) {
	cfg, err := loadConfigWithEndpoint(ctx, "us-east-1", resolver.endpointURL)
	if err != nil {
		return nil, err
	}
	output, err := ec2.NewFromConfig(cfg).DescribeRegions(ctx, &ec2.DescribeRegionsInput{})
	if err != nil {
		return nil, err
	}
	regions := make([]string, 0, len(output.Regions))
	for _, region := range output.Regions {
		if name := aws.ToString(region.RegionName); name != "" {
			regions = append(regions, name)
		}
	}
	return regions, nil
}

type onboardOptions struct {
	floci             bool
	endpointURL       string
	lambdaEndpointURL string
}

func parseOnboardOptions(args []string) (onboardOptions, error) {
	options := onboardOptions{}
	fs := flag.NewFlagSet("onboard", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&options.floci, "floci", false, "deploy to a local Floci gateway")
	fs.StringVar(&options.endpointURL, "floci-endpoint", envOr("AWS_ENDPOINT_URL", "http://localhost:4566"), "Floci gateway URL")
	fs.StringVar(&options.lambdaEndpointURL, "floci-lambda-endpoint", envOr("AWS_LAMBDA_ENDPOINT_URL", "http://floci:4566"), "Floci gateway URL from Lambda containers")
	if err := fs.Parse(args); err != nil {
		return onboardOptions{}, err
	}
	if fs.NArg() != 0 {
		return onboardOptions{}, fmt.Errorf("onboard does not accept positional arguments")
	}
	usedFlociEndpoint := false
	fs.Visit(func(visited *flag.Flag) {
		usedFlociEndpoint = usedFlociEndpoint || visited.Name == "floci-endpoint" || visited.Name == "floci-lambda-endpoint"
	})
	if !options.floci && usedFlociEndpoint {
		return onboardOptions{}, fmt.Errorf("--floci-endpoint and --floci-lambda-endpoint require --floci")
	}
	return options, nil
}

func onboard(ctx context.Context, args []string) error {
	options, err := parseOnboardOptions(args)
	if err != nil {
		return err
	}
	endpointURL, lambdaEndpointURL := "", ""
	defaults := onboarding.Defaults{Realtime: true, InitialScan: true}
	if options.floci {
		endpointURL, lambdaEndpointURL = options.endpointURL, options.lambdaEndpointURL
		defaults.Realtime = false
		fmt.Printf("Floci demo mode: deploying through %s. Real-time events are disabled because Floci does not support CloudTrail. Use a real Slack bot token to receive the initial-scan alert.\n", endpointURL)
	}
	result, err := onboarding.RunWithDefaults(ctx, onboardingAWSResolver{endpointURL: endpointURL}, onboarding.NewSlackVerifier(nil, ""), defaults)
	if errors.Is(err, onboarding.ErrCancelled) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("run onboarding: %w", err)
	}
	localArtifacts := installOptions{}
	if options.floci {
		if err := resetFlociDeployment(ctx, result.Region, endpointURL); err != nil {
			return err
		}
		if err := buildLocalLambdaArtifacts(ctx); err != nil {
			return err
		}
		localArtifacts = installOptions{
			scannerZip:  "terraform/build/scanner.zip",
			notifierZip: "terraform/build/notifier.zip",
			reactorZip:  "terraform/build/reactor.zip",
		}
	}
	return installWithOptions(ctx, installOptions{
		region:            result.Region,
		stackName:         "cloudreaper-alerts",
		slackBotToken:     result.SlackBotToken,
		slackChannelID:    result.SlackChannelID,
		schedule:          result.Schedule,
		realtime:          result.Realtime,
		lambdaArch:        defaultLambdaArch(),
		release:           defaultRelease(),
		initialScan:       result.InitialScan,
		endpointURL:       endpointURL,
		lambdaEndpointURL: lambdaEndpointURL,
		scannerZip:        localArtifacts.scannerZip,
		notifierZip:       localArtifacts.notifierZip,
		reactorZip:        localArtifacts.reactorZip,
	})
}

func buildLocalLambdaArtifacts(ctx context.Context) error {
	command := exec.CommandContext(ctx, "make", "lambdas")
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("build local Lambda artifacts: %w", err)
	}
	return nil
}

func resetFlociDeployment(ctx context.Context, region, endpointURL string) error {
	cfg, err := loadConfigWithEndpoint(ctx, region, endpointURL)
	if err != nil {
		return err
	}
	stackName := "cloudreaper-alerts"
	stackClient := cloudformation.NewFromConfig(cfg)
	if _, err := stackClient.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{StackName: aws.String(stackName)}); err == nil {
		fmt.Printf("Resetting existing Floci stack %s...\n", stackName)
		if _, err := stackClient.DeleteStack(ctx, &cloudformation.DeleteStackInput{StackName: aws.String(stackName)}); err != nil {
			return fmt.Errorf("delete existing Floci stack: %w", err)
		}
		if err := cloudformation.NewStackDeleteCompleteWaiter(stackClient).Wait(ctx, &cloudformation.DescribeStacksInput{StackName: aws.String(stackName)}, 2*time.Minute); err != nil {
			return fmt.Errorf("wait for existing Floci stack deletion: %w", err)
		}
	}
	_, err = secretsmanager.NewFromConfig(cfg).DeleteSecret(ctx, &secretsmanager.DeleteSecretInput{
		SecretId:                   aws.String(projectName + "/slack-webhook"),
		ForceDeleteWithoutRecovery: aws.Bool(true),
	})
	if err != nil {
		return fmt.Errorf("reset Floci Slack secret: %w", err)
	}
	return nil
}

func status(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	region := fs.String("region", envOr("AWS_REGION", "us-east-1"), "AWS region")
	stackName := fs.String("stack-name", "cloudreaper-alerts", "CloudFormation stack name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig(ctx, *region)
	if err != nil {
		return err
	}
	client := cloudformation.NewFromConfig(cfg)
	out, err := client.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{StackName: stackName})
	if err != nil {
		return err
	}
	if len(out.Stacks) == 0 {
		return fmt.Errorf("stack %s not found", *stackName)
	}
	fmt.Printf("Stack: %s\nStatus: %s\nRegion: %s\n", *stackName, out.Stacks[0].StackStatus, *region)
	printOutputs(outputsFromStack(out.Stacks[0]))
	return nil
}

func invokeScan(ctx context.Context, args []string, sendClean bool) error {
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	region := fs.String("region", envOr("AWS_REGION", "us-east-1"), "AWS region")
	stackName := fs.String("stack-name", "cloudreaper-alerts", "CloudFormation stack name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig(ctx, *region)
	if err != nil {
		return err
	}
	outs, err := stackOutputs(ctx, cfg, *stackName)
	if err != nil {
		return err
	}
	return invokeScanner(ctx, cfg, outs["ScannerFunctionName"], sendClean)
}

func uninstall(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ExitOnError)
	region := fs.String("region", envOr("AWS_REGION", "us-east-1"), "AWS region")
	stackName := fs.String("stack-name", "cloudreaper-alerts", "CloudFormation stack name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig(ctx, *region)
	if err != nil {
		return err
	}
	client := cloudformation.NewFromConfig(cfg)
	if _, err := client.DeleteStack(ctx, &cloudformation.DeleteStackInput{StackName: stackName}); err != nil {
		return err
	}
	fmt.Printf("Deleting stack %s...\n", *stackName)
	return cloudformation.NewStackDeleteCompleteWaiter(client).Wait(ctx, &cloudformation.DescribeStacksInput{StackName: stackName}, 10*time.Minute)
}

func prepareArtifacts(ctx context.Context, release, arch, scannerPath, notifierPath, reactorPath string) (map[string]artifact, error) {
	assetArch := map[string]string{"x86_64": "amd64", "arm64": "arm64"}[arch]
	versionPart := strings.TrimPrefix(release, "v")
	assets := map[string]artifact{
		"scanner":  {name: fmt.Sprintf("%s_scanner_lambda_%s_linux_%s.zip", repoName, versionPart, assetArch), path: scannerPath},
		"notifier": {name: fmt.Sprintf("%s_notifier_lambda_%s_linux_%s.zip", repoName, versionPart, assetArch), path: notifierPath},
		"reactor":  {name: fmt.Sprintf("%s_reactor_lambda_%s_linux_%s.zip", repoName, versionPart, assetArch), path: reactorPath},
	}
	for id, a := range assets {
		if a.path == "" {
			path, err := downloadAsset(ctx, release, a.name)
			if err != nil {
				return nil, err
			}
			a.path = path
		}
		a.key = fmt.Sprintf("releases/%s/%s", release, filepath.Base(a.name))
		assets[id] = a
	}
	return assets, nil
}

func downloadAsset(ctx context.Context, release, name string) (string, error) {
	url := fmt.Sprintf("https://github.com/%s/%s/releases/download/%s/%s", repoOwner, repoName, release, name)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("download %s: %s", url, resp.Status)
	}
	path := filepath.Join(os.TempDir(), name)
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.Copy(f, resp.Body); err != nil {
		return "", err
	}
	fmt.Printf("Downloaded %s\n", name)
	return path, nil
}

func ensureBucket(ctx context.Context, cfg aws.Config, bucket, region string) error {
	client := newS3Client(cfg)
	_, err := client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(bucket)})
	if err == nil {
		return nil
	}
	in := &s3.CreateBucketInput{Bucket: aws.String(bucket)}
	if region != "us-east-1" {
		in.CreateBucketConfiguration = &s3types.CreateBucketConfiguration{LocationConstraint: s3types.BucketLocationConstraint(region)}
	}
	if _, err := client.CreateBucket(ctx, in); err != nil {
		return fmt.Errorf("create artifact bucket %s: %w", bucket, err)
	}
	return s3.NewBucketExistsWaiter(client).Wait(ctx, &s3.HeadBucketInput{Bucket: aws.String(bucket)}, 2*time.Minute)
}

func uploadArtifacts(ctx context.Context, cfg aws.Config, bucket string, artifacts map[string]artifact) error {
	client := newS3Client(cfg)
	for _, a := range artifacts {
		data, err := os.ReadFile(a.path)
		if err != nil {
			return err
		}
		_, err = client.PutObject(ctx, &s3.PutObjectInput{
			Bucket:      aws.String(bucket),
			Key:         aws.String(a.key),
			Body:        bytes.NewReader(data),
			ContentType: aws.String("application/zip"),
		})
		if err != nil {
			return fmt.Errorf("upload %s: %w", a.name, err)
		}
		fmt.Printf("Uploaded s3://%s/%s\n", bucket, a.key)
	}
	return nil
}

func newS3Client(cfg aws.Config) *s3.Client {
	if cfg.BaseEndpoint != nil {
		return s3.NewFromConfig(cfg, func(options *s3.Options) {
			options.UsePathStyle = true
		})
	}
	return s3.NewFromConfig(cfg)
}

func deployStack(ctx context.Context, cfg aws.Config, stackName string, params map[string]string) error {
	client := cloudformation.NewFromConfig(cfg)
	_, err := client.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{StackName: aws.String(stackName)})
	exists := err == nil
	parameters := make([]cfntypes.Parameter, 0, len(params))
	for k, v := range params {
		parameters = append(parameters, cfntypes.Parameter{ParameterKey: aws.String(k), ParameterValue: aws.String(v)})
	}
	caps := []cfntypes.Capability{cfntypes.CapabilityCapabilityNamedIam}
	if !exists {
		_, err = client.CreateStack(ctx, &cloudformation.CreateStackInput{
			StackName:    aws.String(stackName),
			TemplateBody: aws.String(cfn.Template),
			Parameters:   parameters,
			Capabilities: caps,
		})
		if err != nil {
			return err
		}
		fmt.Printf("Creating CloudFormation stack %s...\n", stackName)
		return cloudformation.NewStackCreateCompleteWaiter(client).Wait(ctx, &cloudformation.DescribeStacksInput{StackName: aws.String(stackName)}, 10*time.Minute)
	}
	_, err = client.UpdateStack(ctx, &cloudformation.UpdateStackInput{
		StackName:    aws.String(stackName),
		TemplateBody: aws.String(cfn.Template),
		Parameters:   parameters,
		Capabilities: caps,
	})
	if err != nil {
		if strings.Contains(err.Error(), "No updates are to be performed") {
			fmt.Printf("Stack %s already up to date.\n", stackName)
			return nil
		}
		return err
	}
	fmt.Printf("Updating CloudFormation stack %s...\n", stackName)
	return cloudformation.NewStackUpdateCompleteWaiter(client).Wait(ctx, &cloudformation.DescribeStacksInput{StackName: aws.String(stackName)}, 10*time.Minute)
}

func stackOutputs(ctx context.Context, cfg aws.Config, stackName string) (map[string]string, error) {
	client := cloudformation.NewFromConfig(cfg)
	out, err := client.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{StackName: aws.String(stackName)})
	if err != nil {
		return nil, err
	}
	if len(out.Stacks) == 0 {
		return nil, fmt.Errorf("stack %s not found", stackName)
	}
	return outputsFromStack(out.Stacks[0]), nil
}

func outputsFromStack(stack cfntypes.Stack) map[string]string {
	outs := map[string]string{}
	for _, o := range stack.Outputs {
		outs[aws.ToString(o.OutputKey)] = aws.ToString(o.OutputValue)
	}
	return outs
}

func invokeScanner(ctx context.Context, cfg aws.Config, functionName string, sendClean bool) error {
	if functionName == "" {
		return errors.New("stack output ScannerFunctionName is empty")
	}
	payload, _ := json.Marshal(map[string]bool{"sendClean": sendClean})
	out, err := lambda.NewFromConfig(cfg).Invoke(ctx, &lambda.InvokeInput{
		FunctionName: aws.String(functionName),
		Payload:      payload,
	})
	if err != nil {
		return err
	}
	if out.FunctionError != nil {
		return fmt.Errorf("scanner returned %s: %s", aws.ToString(out.FunctionError), string(out.Payload))
	}
	fmt.Printf("Scanner invoked: %s\n", strings.TrimSpace(string(out.Payload)))
	return nil
}

func loadConfig(ctx context.Context, region string) (aws.Config, error) {
	return loadConfigWithEndpoint(ctx, region, os.Getenv("AWS_ENDPOINT_URL"))
}

func loadConfigWithEndpoint(ctx context.Context, region, endpointURL string) (aws.Config, error) {
	options := []func(*config.LoadOptions) error{config.WithRegion(region)}
	if endpointURL != "" {
		options = append(options,
			config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")),
			config.WithBaseEndpoint(endpointURL),
		)
	}
	return config.LoadDefaultConfig(ctx, options...)
}

func currentAccountID(ctx context.Context, cfg aws.Config) (string, error) {
	out, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return "", err
	}
	return aws.ToString(out.Account), nil
}

func printOutputs(outs map[string]string) {
	for _, key := range []string{"QueueUrl", "ScannerFunctionName", "NotifierFunctionName", "ReactorFunctionName", "SlackSecretName", "ScanScheduleRuleName"} {
		if val := outs[key]; val != "" {
			fmt.Printf("%s: %s\n", key, val)
		}
	}
}

func defaultRelease() string {
	if version != "" && version != "dev" {
		return "v" + strings.TrimPrefix(version, "v")
	}
	return "v0.2.0"
}

func defaultLambdaArch() string {
	if runtime.GOARCH == "arm64" {
		return "arm64"
	}
	return "x86_64"
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func usage() {
	fmt.Fprintf(os.Stderr, `Usage:
  cloudreaper onboard [--floci]
  cloudreaper install --slack-bot-token TOKEN --slack-channel-id CHANNEL_ID [--region us-east-1]
  cloudreaper status [--region us-east-1]
  cloudreaper scan-now [--region us-east-1]
  cloudreaper test-alert [--region us-east-1]
  cloudreaper uninstall [--region us-east-1]
`)
}
