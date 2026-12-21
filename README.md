# AWS Serverless Mail Platform

[![CI](https://github.com/ZoFirsT/aws-serverless-mail/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/ZoFirsT/aws-serverless-mail/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

A multi-domain email platform for organizations, with a webmail client and an admin panel in the spirit of Roundcube and Mailu.
It runs entirely serverless on AWS: **no always-on servers, about $4.5/month to start, about $28/month for a 50-person team.**

> **Status:** Phase 1 (MVP webmail) is nearly complete. Progress is tracked in [Milestones](https://github.com/ZoFirsT/aws-serverless-mail/milestones). This is a portfolio project with a single maintainer, and the name is a working title.

## Features

- **Multiple domains in one deployment**: add a domain in the admin panel, then create the DNS records it lists in Cloudflare (or let the platform create them through the API). The platform verifies the domain and activates it automatically.
- **Per-domain accounts**: users sign in with their full email address. Roles: Super admin, Domain admin and User.
- **Webmail**: three-pane layout, folders, compose/reply/forward, attachments, search (including Thai text), drafts, sender name, signatures, dark mode, Thai and English UI.
- **Mailu-style admin**: aliases, catch-all, alias domains, quotas, forwarding, auto-reply, filters.
- **Deliverability**: SPF, DKIM and DMARC alignment for every domain through Amazon SES.
- **Security**: MFA, app passwords, HTML sanitization with sandboxed rendering, tracking-pixel blocking, tenant isolation, outbound abuse guardrails.
- **New-mail notifications**: Web Push (PWA) that arrives even when the app is closed, on desktop, Android and iPhone, with quiet hours and a list of senders to hear from.
- **Moving in**: an operator command imports a mailbox exported from another host, with folders, dates and read state ([guide](docs/import.md)).
- **Phase 2**: an IMAP and SMTP submission gateway (Go) for Thunderbird, iOS Mail and Outlook.

## Architecture

```mermaid
flowchart LR
    ext["Internet mail"] -->|"MX"| sesin["SES Receiving"]
    sesin --> s3[("S3<br/>raw MIME")]
    sesin --> q["SNS → SQS"]
    q --> ingest["λ ingest"]
    ingest --> ddb[("DynamoDB")]
    user["Browser"] --> cf["CloudFront"]
    cf --> api["HTTP API → λ api"]
    api --> ddb
    api --> s3
    api --> out["SQS → λ sender"]
    out --> sesout["SES Sending"]
    sesout --> ext
    apps["Mail apps"] -.->|"Phase 2"| gw["IMAP/SMTP gateway<br/>EC2 Spot"]
    gw --> ddb
```

Full design: [docs/architecture.md](docs/architecture.md)

## Tech stack

| Layer | Tech |
|---|---|
| Mail edge | Amazon SES (receipt rules, SESv2, Easy DKIM) |
| Compute | AWS Lambda (Go, arm64), EventBridge (scheduled rules), EC2 Spot (Phase 2) |
| Data | DynamoDB single-table (on-demand), S3 + lifecycle |
| API & auth | API Gateway HTTP API, Cognito (Lite), CloudFront |
| Frontend | React, TypeScript, Vite, TanStack Query/Virtual, TipTap |
| IaC & CI/CD | AWS CDK (TypeScript), GitHub Actions + OIDC |
| DNS | Cloudflare |

## Documentation

| Document | Contents |
|---|---|
| [Architecture](docs/architecture.md) | components, flows, data model, API, security, testing |
| [Design system](docs/design-system.md) | The webmail's look: tokens, layout, component recipes, rules |
| [DNS setup](docs/dns-setup.md) | DNS records to create in Cloudflare for each domain |
| [Moving mail in](docs/import.md) | Export a mailbox from another host and import it |
| [Cost estimate](docs/cost-estimate.md) | Costs for two scenarios, break-even points, what was cut to save money |
| [Decisions](docs/decisions.md) | Every architecture decision record (ADR-001 … ADR-019) with its rationale |
| [Roadmap](docs/roadmap.md) | Phases 0–3 with checklists |
| [Deployment](docs/deployment.md) | First-time AWS bootstrap, GitHub OIDC setup, CI/CD |

## Development

```bash
make install   # npm ci (infra, web)
make test      # Go + CDK assertions + web tests
make lint      # go vet, golangci-lint, tsc, oxlint
make build     # cdk synth + vite build
make ddb-local && DYNAMODB_ENDPOINT=http://localhost:8000 make test   # include integration tests on DynamoDB Local
make e2e       # Playwright against the full local stack (no AWS account needed)
```

| Folder | Contents |
|---|---|
| `backend/` | Go module shared by the Lambdas and the gateway |
| `infra/` | AWS CDK (TypeScript) |
| `web/` | React + Vite webmail and admin panel |
| `docs/` | Design, ADRs, runbooks |

## Contributing & security

- How to contribute: [CONTRIBUTING.md](CONTRIBUTING.md) and the [Code of Conduct](CODE_OF_CONDUCT.md).
- Found a vulnerability? Report it privately as described in [SECURITY.md](SECURITY.md). Do not open a public issue.
- The repository contains no real domains, AWS account IDs or personal email addresses. Real values live only in GitHub secrets and local CDK context ([ADR-013](docs/decisions.md#adr-013)).

## License

[MIT](LICENSE)
