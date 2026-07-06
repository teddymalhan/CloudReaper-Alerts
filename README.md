<h1 align="center">CloudReaper Alerts</h1>

<p align="center">
  <a href="https://github.com/teddymalhan/CloudReaper-Alerts/actions/workflows/go.yml"><img src="https://github.com/teddymalhan/CloudReaper-Alerts/actions/workflows/go.yml/badge.svg" alt="Build status"></a>
  <a href="https://github.com/teddymalhan/CloudReaper-Alerts/releases/latest"><img src="https://img.shields.io/github/v/release/teddymalhan/CloudReaper-Alerts" alt="Latest release"></a>
  <a href="https://github.com/teddymalhan/CloudReaper-Alerts/blob/main/LICENSE"><img src="https://img.shields.io/github/license/teddymalhan/CloudReaper-Alerts" alt="License"></a>
  <a href="https://go.dev/"><img src="https://img.shields.io/github/go-mod/go-version/teddymalhan/CloudReaper-Alerts" alt="Go version"></a>
</p>

<img width="2377" height="1995" alt="bettershot_1781242034744" src="https://github.com/user-attachments/assets/c8b237fa-d84a-446a-b226-f5b48f918f04" />

<p align="center">
An AWS-native <b>Go + CloudFormation</b> system that deploys scheduled and near-real-time orphan
resource alerts into your AWS account, then posts findings to Slack through SQS-backed Lambdas.
</p>


## Architecture

<img width="2314" height="2091" alt="My First Board (3)" src="https://github.com/user-attachments/assets/e073ef5b-9284-4832-b46a-b8b6a290293e" />


## Install on AWS

Fast path: install the CLI, give it a Slack incoming webhook, and let it deploy the CloudFormation
stack into your account:

```bash
cloudreaper install \
  --region us-east-1 \
  --slack-webhook "$SLACK_WEBHOOK_URL"
```

The installer uploads the release Lambda zips to an account-local S3 bucket, deploys the
CloudFormation stack, runs an immediate scan, and sends a clean test alert when there are no
orphans. No EC2 host or daemon is required.

Daily commands:

```bash
cloudreaper status
cloudreaper scan-now
cloudreaper test-alert
cloudreaper uninstall
```

The AWS stack contains:

- EventBridge scheduled scanner Lambda (`rate(15 minutes)` by default)
- optional CloudTrail → EventBridge → reactor Lambda for near-real-time EC2 orphan events
- SQS main queue + DLQ
- notifier Lambda
- Secrets Manager Slack webhook secret

Terraform remains available under [`terraform/`](terraform/) as the legacy Floci/local target.

## Building

```bash
make package       # everything: CLIs → build/, Lambda zips → terraform/build/
make cli           # cloudreaper + detector + sender
make lambdas       # scanner.zip + notifier.zip + reactor.zip

make test          # go test ./...
make clean         # remove all build output
```

Override `LAMBDA_GOARCH` if your real Lambda arch differs from your machine (e.g. `make lambdas LAMBDA_GOARCH=amd64`).

## Contributing

Contributions are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for the
development workflow, and [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) for
community standards. Security issues should be reported per
[SECURITY.md](SECURITY.md) rather than as a public issue.

## License

[MIT](LICENSE)
