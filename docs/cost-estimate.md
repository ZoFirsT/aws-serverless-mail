# Cost estimate

> Approximate prices as of December 2026, region `ap-southeast-1` (Singapore), SES on **à la carte**, excluding taxes and domain registration.
> Figures marked "≈" are estimates based on us-east-1 prices plus the Singapore difference. Check them in the AWS Pricing Calculator before relying on them.

## Base prices used in the calculations

| Item | Price |
|---|---|
| SES inbound | $0.10 / 1,000 messages + $0.09 / 1,000 chunks (1 chunk = 256 KB) |
| SES outbound | $0.10 / 1,000 messages + $0.12 / GB of attachments |
| SES Mail Manager ingress endpoint (not used) | $50 / endpoint / month |
| Public IPv4 | $0.005 / hour ≈ $3.65 / month |
| S3 Standard (Singapore) | ≈ $0.025 / GB-month |
| Cognito Lite | Free for 10,000 MAU (does not expire) |
| CloudFront | Free 1 TB + 10M requests / month (always free) |
| CloudFront distribution tenants (one per domain with its own web names) | First 10 free, then $20 / month for up to 200. The platform stops at 10 ([ADR-018](decisions.md#adr-018)) |
| Web Push | Free: sent straight to the browsers' push services |
| Lambda, SQS, SNS, Step Functions, EventBridge Scheduler | Within the always-free tier at these volumes |

---

## Scenario A: small team / portfolio demo

2 domains, 10 users, 300 inbound messages/day (≈ 9,000/month), 100 outbound messages/day (≈ 3,000/month), 20 GB of storage, API ≈ 450k requests/month

| Item | Calculation | $/month |
|---|---|---|
| SES inbound | 9,000 × ($0.10 + $0.09) / 1,000 (assuming 1 chunk/message) | 1.71 |
| SES outbound | 3,000 × $0.10 / 1,000 + 1 GB × $0.12 | 0.42 |
| S3 | 20 GB × $0.025 + requests | ≈ 0.80 |
| DynamoDB on-demand | ≈ 0.2M WRU + 1M RRU + 1 GB + PITR | ≈ 0.60 |
| API Gateway HTTP API | 0.45M requests | ≈ 0.50 |
| CloudWatch Logs | ≈ 0.5 GB, 14-day retention | ≈ 0.40 |
| Lambda / SQS / SNS / Step Functions | free tier | 0.00 |
| CloudFront + ACM + Cognito | free tier | 0.00 |
| Cloudflare DNS | Free | 0.00 |
| **Total** | | **≈ $4.5** |

## Scenario B: 50-person company

5 domains, 50 users, 2,000 inbound messages/day (≈ 60,000/month), 500 outbound messages/day (≈ 15,000/month), 250 GB of storage, API ≈ 2.25M requests/month

| Item | Calculation | $/month |
|---|---|---|
| SES inbound | 60,000 × $0.19 / 1,000 | 11.40 |
| SES outbound | 15,000 × $0.10 / 1,000 + 5 GB × $0.12 | 2.10 |
| S3 | 150 GB Standard + 100 GB Glacier IR (via lifecycle) + requests | ≈ 5.30 |
| DynamoDB on-demand | ≈ 1M WRU + 8M RRU + 5 GB + PITR | ≈ 4.30 |
| API Gateway HTTP API | 2.25M requests | ≈ 2.40 |
| Lambda | ≈ 3M invocations (slightly above the free tier) | ≈ 0.40 |
| CloudWatch Logs | ≈ 3 GB | ≈ 2.00 |
| **Total** | | **≈ $28 (≈ $0.56 per user per month)** |

## Phase 2 add-on: IMAP/SMTP gateway

| Item | $/month |
|---|---|
| EC2 t4g.nano Spot (On-Demand ≈ $3.9) | ≈ 1.5–2.0 |
| Public IPv4 (Elastic IP) | 3.65 |
| EBS gp3 8 GB | ≈ 0.77 |
| Data transfer out (100 GB/month free across all services) | 0.00 |
| **Total** | **≈ $6 (Spot) / ≈ $8.3 (On-Demand)** |

---

## Comparison with alternatives

| Option | Fixed cost with no mail at all | At Scenario B | Ops burden |
|---|---|---|---|
| **This design (Phase 1)** | < $1 | ≈ $28 | Very low; no OS to maintain |
| **This design + gateway** | ≈ $7 | ≈ $34 | Low (stateless instance) |
| Mailu on EC2 (t4g.medium, because ClamAV + Rspamd use a lot of RAM) | ≈ $35–40 | ≈ $35–40 + SES relay | High: port 25 unblock request, PTR, IP reputation, backups, patching |

**Break-even point**: The largest volume-driven cost is SES inbound (≈ $0.19 / 1,000 messages). Running our own inbound MTA (Postfix/Haraka + Rspamd on t4g.small ≈ $15/month) pays off once inbound mail exceeds ≈ 80,000 messages/month. Below that, SES is cheaper and carries no maintenance burden (see [ADR-001](decisions.md#adr-001)).

---

## What this design leaves out to save money

| Left out / changed | Approximate savings |
|---|---|
| No NAT Gateway (Lambda outside the VPC, gateway in a public subnet + free gateway endpoints) | ≈ $43/month + data processing charges |
| No SES Mail Manager (classic receipt rules instead) | $50/month per endpoint |
| No OpenSearch (DynamoDB filter → SQLite FTS5 on S3 instead) | Hundreds of $/month |
| No RDS/Aurora (DynamoDB on-demand instead) | ≈ $15+/month minimum |
| SES à la carte instead of the Essentials plan (new accounts since July 21, 2026 start on Essentials: outbound $0.16 vs $0.10 per 1,000). Worthwhile at high sending volume; below 10,000 messages/month the difference is under $0.60 ([ADR-012](decisions.md#adr-012)) | ≈ 37% of outbound cost |
| Cloudflare DNS instead of Route 53 | $0.50/domain/month + query charges |
| HTTP API instead of REST API | ≈ 70% of API cost |
| Lambda arm64 (Graviton) + Go | ≈ 20% of compute cost + low memory use |
| SSM Parameter Store instead of Secrets Manager, SSE-S3 instead of KMS CMK | $0.40/secret + $1/key per month |
| S3 lifecycle: Glacier IR for files > 128 KB older than 180 days, delete `tmp/` after 1 day | ≈ 80% of the storage cost of the moved data |
| DynamoDB TTL instead of a cron job for deleting data | Free deletes, no WCU consumed |
| Local delivery (mail between local users does not go through SES) | SES outbound and inbound charges for internal mail |
| Gateway on Spot | ≈ 50–70% of instance cost |
| 14-day log retention, X-Ray not always on | Log costs do not accumulate |

## Cost guardrails

- AWS Budgets alerts at $10 and $25 per month + Cost Anomaly Detection
- Tag every resource with `Project=aws-serverless-mail` to track it in Cost Explorer
- A new AWS account gets up to $200 in Free Tier credits, valid for 6 months, which should cover the whole development period
