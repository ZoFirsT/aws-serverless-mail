# AWS Serverless Mail Platform

[![CI](https://github.com/ZoFirsT/aws-serverless-mail/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/ZoFirsT/aws-serverless-mail/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

ระบบอีเมลหลายโดเมนสำหรับองค์กร มี webmail และ admin panel ให้ความรู้สึกแบบ Mailu/Roundcube
แต่ทำงานบน AWS แบบ serverless ทั้งหมด: **ไม่มี server เปิดทิ้ง, ค่าใช้จ่ายเริ่มต้น ≈ $4.5/เดือน, ทีม 50 คน ≈ $28/เดือน**

> สถานะ: Phase 1 (MVP webmail) ใกล้เสร็จ · ติดตามงานได้ที่ [Milestones](https://github.com/ZoFirsT/aws-serverless-mail/milestones) · เป็นโปรเจกต์ portfolio ที่ดูแลโดยคนเดียว ชื่อโปรเจกต์ยังเป็นชื่อชั่วคราว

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
| Compute | AWS Lambda (Go, arm64), EventBridge (scheduled rules), EC2 Spot (Phase 2) |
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
| [Decisions](docs/decisions.md) | ADR ทุกข้อ (ADR-001 … ADR-016) พร้อมเหตุผล |
| [Roadmap](docs/roadmap.md) | Phase 0–3 พร้อม checklist |
| [Deployment](docs/deployment.md) | bootstrap AWS ครั้งแรก, ตั้งค่า GitHub OIDC, CI/CD |

## Development

```bash
make install   # npm ci (infra, web)
make test      # Go + CDK assertions + web tests
make lint      # go vet, golangci-lint, tsc, oxlint
make build     # cdk synth + vite build
make ddb-local && DYNAMODB_ENDPOINT=http://localhost:8000 make test   # รวม integration tests บน DynamoDB Local
make e2e       # Playwright ทั้ง stack ในเครื่อง (ไม่ต้องมี AWS account)
```

| Folder | เนื้อหา |
|---|---|
| `backend/` | Go module ใช้ร่วมกันระหว่าง Lambda และ gateway |
| `infra/` | AWS CDK (TypeScript) |
| `web/` | React + Vite webmail และ admin |
| `docs/` | design, ADR, runbooks |

## Contributing & security

- วิธีร่วมพัฒนา: [CONTRIBUTING.md](CONTRIBUTING.md) และ [Code of Conduct](CODE_OF_CONDUCT.md)
- พบช่องโหว่ด้านความปลอดภัย: แจ้งแบบส่วนตัวตาม [SECURITY.md](SECURITY.md) ห้ามเปิด issue สาธารณะ
- Repo นี้ไม่มีโดเมนจริง account ID หรืออีเมลส่วนตัว ค่าจริงอยู่ใน GitHub secrets และ CDK context บนเครื่องเท่านั้น ([ADR-013](docs/decisions.md))

## License

[MIT](LICENSE)
