# Roadmap

Each phase ends with something that actually deploys and that the README can list as done.

> The current status of each task is in [GitHub Milestones and Issues](https://github.com/ZoFirsT/aws-serverless-mail/milestones). This file is an overview of the plan.

## Phase 0: Foundations (≈ 1 week)

- [x] AWS account with root MFA (an existing account; see [ADR-012](decisions.md#adr-012))
- [ ] IAM Identity Center user for daily work, instead of root
- [x] AWS Budgets $10, alerts at 80% / forecast 100% / 250%
- [ ] Cost Anomaly Detection
- [x] Check the Lambda concurrency quota (this account has 10) and request an increase to 1,000
- [x] SES production access
- [ ] SES: verify platform domain + custom MAIL FROM (done through domain onboarding in Phase 1)
- [x] Cloudflare: choose the platform domain and hostnames ([ADR-013](decisions.md#adr-013)), disable Email Routing
- [x] Monorepo: `infra/` (CDK), `backend/` (Go), `web/` (Vite) + lint/format/test
- [x] GitHub Actions: OIDC → AWS role, `cdk diff` on PRs, deploy on `main`
- [ ] GitHub environments `staging` / `prod`

**Done when**: a push lets CI deploy an empty stack to staging, and SES is out of the sandbox

## Phase 1: MVP, multi-domain webmail (≈ 4–6 weeks)

**1a: Data & inbound**
- [ ] CDK: DynamoDB table + GSIs, S3 mail store + lifecycle + bucket policy
- [ ] SES receipt rule set → S3 + SNS → SQS (+ DLQ) → λ ingest
- [x] `internal/mailparse`: parse (including TIS-620), sanitize, snippet, thread keys + fixture tests
- [ ] `internal/routing`: user / alias / catch-all / alias domain, idempotency, conditional SendBounce
- [ ] UID/modseq allocation, quota, refcount

**1b: Auth & admin**
- [ ] Cognito User Pool (Lite) + sign-in guard (pre token generation trigger)
- [ ] λ api (Lambdalith) + HTTP API JWT authorizer + principal cache
- [ ] Admin: domains (CreateEmailIdentity, DNS table, BIND export), users, aliases, quotas
- [ ] Step Functions domain verification → `ACTIVE`

**1c: Webmail**
- [ ] Login, MFA, 3-pane layout, folder list, message list (virtualized), message view (sandboxed iframe)
- [ ] Compose / reply / forward / drafts / attachments (presigned upload)
- [ ] λ sender + SQS outbound + guardrails + local delivery
- [ ] λ events: bounce/complaint → status, DSN, automatic pause of sending
- [ ] Delta sync (`/changes`), flags, move, delete, Trash and Junk auto-purge (daily job)
- [ ] Search Phase 1, signatures, i18n Thai/English, dark mode

**1d: Quality**
- [ ] Integration tests (DynamoDB Local + MinIO), Playwright E2E, tenant-isolation tests
- [ ] Alarms + dashboard, mail-tester.com 10/10

**Done when**: add a new domain → set up DNS in Cloudflare → create users → send and receive with Gmail without landing in spam, all through the web UI

## Phase 2: Mail apps & realtime (≈ 3–4 weeks)

- [ ] `cmd/gateway`: IMAP4rev1 + IDLE + MOVE + UIDPLUS, SMTP submission 465/587
- [ ] App passwords (create/revoke/last used)
- [ ] EC2 Spot ASG (1 instance) + Elastic IP + certmagic (Cloudflare DNS-01) + SSM Session Manager
- [ ] `.mobileconfig` for iOS/macOS + SRV records
- [ ] WebSocket push for webmail, SNS → SQS to notify IDLE
- [x] New-mail notifications with Web Push (PWA), including iPhone through Add to Home Screen (#28, [ADR-019](decisions.md#adr-019))
- [ ] Conversation/thread view, vacation auto-reply, forwarding, filters UI
- [ ] Test with Thunderbird, iOS Mail, Outlook + imaptest

**Done when**: an account set up on iPhone with `.mobileconfig` can send and receive, and shows the same mail as webmail

## Phase 3: Polish & showcase

- [ ] Full-text search: per-user SQLite FTS5 trigram on S3
- [ ] Cloudflare auto-DNS (API token)
- [ ] Webhook notifications: Telegram / Slack / Discord / LINE Messaging API
- [ ] DMARC aggregate report viewer (parse `rua` → charts of who sends on behalf of the domain)
- [x] MTA-STS + TLS-RPT (done in Phase 1, #114, [ADR-018](decisions.md#adr-018))
- [ ] Per-domain branded webmail. `mail.company-a.com` already leads to the shared webmail (#114, [ADR-018](decisions.md#adr-018)); what is left is a name and logo of its own
- [ ] Load test (e.g. k6 + an SES sending script) + a report of actual costs from Cost Explorer compared with [cost-estimate](cost-estimate.md)
- [ ] English README + demo GIF + an article explaining the design (ADR)
