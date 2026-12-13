# Roadmap

แต่ละ phase จบแล้ว deploy ได้จริง และเขียนลง README ได้ว่าทำอะไรเสร็จแล้ว

> สถานะล่าสุดของแต่ละงานอยู่ใน [GitHub Milestones และ Issues](https://github.com/ZoFirsT/aws-serverless-mail/milestones) ไฟล์นี้เป็นภาพรวมของแผน

## Phase 0: Foundations (≈ 1 สัปดาห์)

- [x] AWS account พร้อม MFA ของ root (ใช้ account ที่มีอยู่ ดู [ADR-012](decisions.md#adr-012))
- [ ] IAM Identity Center user สำหรับงานประจำ แทน root
- [x] AWS Budgets $10 แจ้งเตือนที่ 80% / forecast 100% / 250%
- [ ] Cost Anomaly Detection
- [x] ตรวจ Lambda concurrency quota (บัญชีนี้ได้ 10) และยื่นขอเพิ่มเป็น 1,000
- [x] SES production access
- [ ] SES: verify platform domain + custom MAIL FROM (ทำผ่าน domain onboarding ใน Phase 1)
- [x] Cloudflare: เลือก platform domain และชื่อ host ([ADR-013](decisions.md#adr-013)), ปิด Email Routing
- [x] Monorepo: `infra/` (CDK), `backend/` (Go), `web/` (Vite) + lint/format/test
- [x] GitHub Actions: OIDC → AWS role, `cdk diff` บน PR, deploy บน `main`
- [ ] GitHub environments `staging` / `prod`

**เสร็จเมื่อ**: push แล้ว CI deploy stack ว่างขึ้น staging ได้ และ SES ออกจาก sandbox แล้ว

## Phase 1: MVP, webmail หลายโดเมน (≈ 4–6 สัปดาห์)

**1a: Data & inbound**
- [ ] CDK: DynamoDB table + GSIs, S3 mail store + lifecycle + bucket policy
- [ ] SES receipt rule set → S3 + SNS → SQS (+ DLQ) → λ ingest
- [x] `internal/mailparse`: parse (รวม TIS-620), sanitize, snippet, thread keys + fixture tests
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
- [ ] λ events: bounce/complaint → status, DSN, auto-suspend
- [ ] Delta sync (`/changes`), flags, move, delete, Trash auto-purge (TTL)
- [ ] Search Phase 1, signatures, i18n ไทย/อังกฤษ, dark mode

**1d: Quality**
- [ ] Integration tests (DynamoDB Local + MinIO), Playwright E2E, tenant-isolation tests
- [ ] Alarms + dashboard, mail-tester.com 10/10

**เสร็จเมื่อ**: เพิ่มโดเมนใหม่ → ตั้ง DNS ใน Cloudflare → สร้างผู้ใช้ → รับ-ส่งกับ Gmail ได้และไม่ตกสแปม ทั้งหมดผ่านหน้าเว็บ

## Phase 2: Mail apps & realtime (≈ 3–4 สัปดาห์)

- [ ] `cmd/gateway`: IMAP4rev1 + IDLE + MOVE + UIDPLUS, SMTP submission 465/587
- [ ] App passwords (สร้าง/เพิกถอน/last used)
- [ ] EC2 Spot ASG (1 instance) + Elastic IP + certmagic (Cloudflare DNS-01) + SSM Session Manager
- [ ] `.mobileconfig` สำหรับ iOS/macOS + SRV records
- [ ] WebSocket push สำหรับ webmail, SNS → SQS แจ้ง IDLE
- [ ] แจ้งเตือนเมลใหม่ด้วย Web Push (PWA) รวมถึง iPhone ผ่าน Add to Home Screen
- [ ] Conversation/thread view, vacation auto-reply, forwarding, filters UI
- [ ] ทดสอบกับ Thunderbird, iOS Mail, Outlook + imaptest

**เสร็จเมื่อ**: ตั้งค่าบัญชีบน iPhone ด้วย `.mobileconfig` แล้วรับ-ส่งได้ และเห็นเมลชุดเดียวกับ webmail

## Phase 3: Polish & showcase

- [ ] Full-text search: SQLite FTS5 trigram ต่อผู้ใช้บน S3
- [ ] Cloudflare auto-DNS (API token)
- [ ] แจ้งเตือนผ่าน webhook: Telegram / Slack / Discord / LINE Messaging API
- [ ] DMARC aggregate report viewer (parse `rua` → กราฟว่าใครส่งในนามโดเมน)
- [ ] MTA-STS + TLS-RPT
- [ ] Branded webmail ต่อโดเมน (`mail.company-a.com`) ด้วย CloudFront alternate domains หรือ multi-tenant distribution (ตรวจราคาก่อน)
- [ ] Load test (เช่น k6 + สคริปต์ส่ง SES) + รายงานค่าใช้จ่ายจริงจาก Cost Explorer เทียบกับ [cost-estimate](cost-estimate.md)
- [ ] README ภาษาอังกฤษ + demo GIF + บทความอธิบาย design (ADR)
