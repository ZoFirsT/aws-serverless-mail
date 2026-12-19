# Contributing

Thanks for your interest. This is a one-person portfolio project, so the
roadmap is the maintainer's. Issues and small pull requests are welcome.
Before you start anything large, open an issue so we can agree on it first.

## Before you start

- Design: [docs/architecture.md](docs/architecture.md). Decisions and their reasons: [docs/decisions.md](docs/decisions.md). Plan: [docs/roadmap.md](docs/roadmap.md). Status is tracked in GitHub milestones and issues.
- Everything is written in English: docs, code, comments, commit messages and PRs.

## Repository layout

| Path | What |
|---|---|
| `backend/` | Go module. `internal/` holds `api` (webmail HTTP handlers), `auth`, `dnsrecords`, `mailparse`, `routing`, `store` (DynamoDB), `ingest` and `rulesets`. `storetest` creates DynamoDB Local tables. `integration` tests the handlers on the real store (tenant isolation). `e2e` runs the whole API locally for the browser tests. `cmd/` holds the Lambdas and `mailctl` (operator CLI). |
| `infra/` | CDK app, one stack per area (`MailFoundation`, `MailData`, `MailInbound`, `MailOutbound`, `MailAuth`, `MailApi`, `MailWeb`, …). Physical names live in `lib/names.ts`. Every resource uses the `aws-serverless-mail-*` prefix, and `infra/test/app.test.ts` enforces it. |
| `web/` | React + Vite webmail and admin, with Playwright tests in `web/e2e`. |
| `docs/` | Design, ADRs, runbooks. |

## Setup

Requirements:
- Go (version in `backend/go.mod`)
- Node.js (version in `.nvmrc`)
- Docker, for DynamoDB Local

```bash
make install        # npm ci for infra and web
make ddb-local      # DynamoDB Local on :8000
export DYNAMODB_ENDPOINT=http://localhost:8000
make test lint build
make e2e            # Playwright on the whole local stack (first run: cd web && npx playwright install chromium)
```

You do not need an AWS account to build or test. `cdk synth` and every test run offline.

## Pull requests

1. Branch from `main` (`feat/…`, `fix/…`, `docs/…`).
2. Write or extend the tests first. Go coverage stays at 80% or more per package. Infra tests use `aws-cdk-lib/assertions`.
3. Run `make test lint build`. If you change `.github/workflows`, also run `go run github.com/rhysd/actionlint/cmd/actionlint@latest`.
4. Use [Conventional Commits](https://www.conventionalcommits.org/) (`feat:`, `fix:`, `docs:`, `test:`, `ci:`, `chore:`).
5. Fill in the PR template and link the issue.

CI runs on every PR. Jobs that need AWS (`cdk diff`, deploy) run only for branches in this repository, never for forks.

## Never commit

ADR-013 lists what must never go into the repository, issues, PRs or CI logs:
- real domains or hostnames
- AWS account IDs
- personal email addresses
- secrets of any kind

Use `example.com`, `example.net`, `<web-host>` and `123456789012` instead. Logs must not contain email addresses; log message IDs and user IDs.

## Conduct

By taking part you agree to follow the [Code of Conduct](CODE_OF_CONDUCT.md).
