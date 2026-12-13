# AWS Serverless Mail Platform

ระบบอีเมลหลายโดเมนสำหรับองค์กร มี webmail และ admin panel ให้ความรู้สึกแบบ Mailu/Roundcube
แต่ทำงานบน AWS แบบ serverless ทั้งหมด: **ไม่มี server เปิดทิ้ง, ค่าใช้จ่ายเริ่มต้น ≈ $4.5/เดือน, ทีม 50 คน ≈ $28/เดือน**

> สถานะ: Phase 0 (foundations) · ติดตามงานได้ที่ [Milestones](https://github.com/ZoFirsT/aws-serverless-mail/milestones) · ชื่อโปรเจกต์ยังเป็นชื่อชั่วคราว

## Features

- **หลายโดเมนในระบบเดียว**: เพิ่มโดเมนจาก admin panel แล้วตั้ง DNS ใน Cloudflare ตามตารางที่ระบบสร้างให้ (หรือให้ระบบตั้งให้ผ่าน API) ระบบตรวจและเปิดใช้งานอัตโนมัติ
- **บัญชีแยกตามโดเมน**: login ด้วยอีเมลเต็ม มี Super admin / Domain admin / User
- **Webmail**: 3-pane, folders, compose/reply/forward, ไฟล์แนบ, ค้นหา (ภาษาไทยได้), drafts, signatures, dark mode, ไทย/อังกฤษ
- **Mailu-style admin**: aliases, catch-all, alias domains, quotas, forwarding, auto-reply, filters
- **Deliverability**: SPF + DKIM + DMARC align ทุกโดเมนผ่าน Amazon SES
- **Security**: MFA, app passwords, HTML sanitize + sandboxed rendering, บล็อก tracking pixel, tenant isolation, outbound abuse guardrails
- **แจ้งเตือนเมลใหม่**: Web Push (PWA) เด้งได้แม้ปิดเว็บ ทั้งคอม, Android และ iPhone + webhook ไป Telegram/Slack/LINE
- **Phase 2**: IMAP + SMTP submission gateway (Go) สำหรับ Thunderbird / iOS Mail / Outlook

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

รายละเอียดเต็ม: [docs/architecture.md](docs/architecture.md)

## Tech stack

| Layer | Tech |
|---|---|
| Mail edge | Amazon SES (receipt rules, SESv2, Easy DKIM) |
| Compute | AWS Lambda (Go, arm64), Step Functions, EC2 Spot (Phase 2) |
| Data | DynamoDB single-table (on-demand), S3 + lifecycle |
| API & auth | API Gateway HTTP API, Cognito (Lite), CloudFront |
| Frontend | React, TypeScript, Vite, TanStack Query/Virtual, TipTap |
| IaC & CI/CD | AWS CDK (TypeScript), GitHub Actions + OIDC |
| DNS | Cloudflare |

## Documentation

| เอกสาร | เนื้อหา |
|---|---|
| [Architecture](docs/architecture.md) | components, flows, data model, API, security, testing |
| [DNS setup](docs/dns-setup.md) | record ที่ต้องตั้งใน Cloudflare ต่อโดเมน |
| [Cost estimate](docs/cost-estimate.md) | ค่าใช้จ่าย 2 scenario, จุดคุ้มทุน, สิ่งที่ตัดออกเพื่อประหยัด |
| [Decisions](docs/decisions.md) | ADR 12 ข้อ พร้อมเหตุผล |
| [Roadmap](docs/roadmap.md) | Phase 0–3 พร้อม checklist |
| [Deployment](docs/deployment.md) | bootstrap AWS ครั้งแรก, ตั้งค่า GitHub OIDC, CI/CD |

## Development

```bash
make install   # npm ci (infra, web)
make test      # Go + CDK assertions + web tests
make lint      # go vet, golangci-lint, tsc, oxlint
make build     # cdk synth + vite build
```

| Folder | เนื้อหา |
|---|---|
| `backend/` | Go module ใช้ร่วมกันระหว่าง Lambda และ gateway |
| `infra/` | AWS CDK (TypeScript) |
| `web/` | React + Vite webmail และ admin |
| `docs/` | design, ADR, runbooks |

## License

[MIT](LICENSE)
