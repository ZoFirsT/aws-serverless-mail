# Cost estimate

> ราคาโดยประมาณ ณ ธันวาคม 2026, region `ap-southeast-1` (Singapore), SES แบบ **à la carte**, ไม่รวมภาษีและค่าจดโดเมน
> ตัวเลขที่มี "≈" คือค่าประมาณจากราคา us-east-1 บวกส่วนต่างของ Singapore. ก่อนใช้จริงควรตรวจใน AWS Pricing Calculator

## ราคาหลักที่ใช้คำนวณ

| รายการ | ราคา |
|---|---|
| SES inbound | $0.10 / 1,000 ฉบับ + $0.09 / 1,000 chunks (1 chunk = 256 KB) |
| SES outbound | $0.10 / 1,000 ฉบับ + $0.12 / GB ของไฟล์แนบ |
| SES Mail Manager ingress endpoint (ไม่ใช้) | $50 / endpoint / เดือน |
| Public IPv4 | $0.005 / ชั่วโมง ≈ $3.65 / เดือน |
| S3 Standard (Singapore) | ≈ $0.025 / GB-เดือน |
| Cognito Lite | ฟรี 10,000 MAU (ไม่หมดอายุ) |
| CloudFront | ฟรี 1 TB + 10M requests / เดือน (always free) |
| Lambda, SQS, SNS, Step Functions, EventBridge Scheduler | อยู่ใน always-free tier ที่ปริมาณระดับนี้ |

---

## Scenario A: ทีมเล็ก / เดโม portfolio

2 โดเมน, 10 ผู้ใช้, เมลเข้า 300 ฉบับ/วัน (≈ 9,000/เดือน), ส่งออก 100 ฉบับ/วัน (≈ 3,000/เดือน), พื้นที่ 20 GB, API ≈ 450k requests/เดือน

| รายการ | วิธีคิด | $/เดือน |
|---|---|---|
| SES inbound | 9,000 × ($0.10 + $0.09) / 1,000 (สมมติ 1 chunk/ฉบับ) | 1.71 |
| SES outbound | 3,000 × $0.10 / 1,000 + 1 GB × $0.12 | 0.42 |
| S3 | 20 GB × $0.025 + requests | ≈ 0.80 |
| DynamoDB on-demand | ≈ 0.2M WRU + 1M RRU + 1 GB + PITR | ≈ 0.60 |
| API Gateway HTTP API | 0.45M requests | ≈ 0.50 |
| CloudWatch Logs | ≈ 0.5 GB, retention 14 วัน | ≈ 0.40 |
| Lambda / SQS / SNS / Step Functions | free tier | 0.00 |
| CloudFront + ACM + Cognito | free tier | 0.00 |
| Cloudflare DNS | ฟรี | 0.00 |
| **รวม** | | **≈ $4.5** |

## Scenario B: บริษัท 50 คน

5 โดเมน, 50 ผู้ใช้, เมลเข้า 2,000 ฉบับ/วัน (≈ 60,000/เดือน), ส่งออก 500 ฉบับ/วัน (≈ 15,000/เดือน), พื้นที่ 250 GB, API ≈ 2.25M requests/เดือน

| รายการ | วิธีคิด | $/เดือน |
|---|---|---|
| SES inbound | 60,000 × $0.19 / 1,000 | 11.40 |
| SES outbound | 15,000 × $0.10 / 1,000 + 5 GB × $0.12 | 2.10 |
| S3 | 150 GB Standard + 100 GB Glacier IR (จาก lifecycle) + requests | ≈ 5.30 |
| DynamoDB on-demand | ≈ 1M WRU + 8M RRU + 5 GB + PITR | ≈ 4.30 |
| API Gateway HTTP API | 2.25M requests | ≈ 2.40 |
| Lambda | ≈ 3M invocations (เกิน free tier เล็กน้อย) | ≈ 0.40 |
| CloudWatch Logs | ≈ 3 GB | ≈ 2.00 |
| **รวม** | | **≈ $28 (≈ $0.56 ต่อผู้ใช้ต่อเดือน)** |

## Phase 2 add-on: IMAP/SMTP gateway

| รายการ | $/เดือน |
|---|---|
| EC2 t4g.nano Spot (On-Demand ≈ $3.9) | ≈ 1.5–2.0 |
| Public IPv4 (Elastic IP) | 3.65 |
| EBS gp3 8 GB | ≈ 0.77 |
| Data transfer out (ฟรี 100 GB/เดือน รวมทุก service) | 0.00 |
| **รวม** | **≈ $6 (Spot) / ≈ $8.3 (On-Demand)** |

---

## เทียบกับทางเลือกอื่น

| ทางเลือก | ค่าคงที่ตอนไม่มีเมลเลย | ที่ Scenario B | ภาระ ops |
|---|---|---|---|
| **ดีไซน์นี้ (Phase 1)** | < $1 | ≈ $28 | ต่ำมาก ไม่มี OS ให้ดูแล |
| **ดีไซน์นี้ + gateway** | ≈ $7 | ≈ $34 | ต่ำ (instance stateless) |
| Mailu บน EC2 (t4g.medium เพราะ ClamAV + Rspamd ใช้ RAM เยอะ) | ≈ $35–40 | ≈ $35–40 + SES relay | สูง: ขอปลด port 25, PTR, IP reputation, backup, patch |

**จุดคุ้มทุน**: ค่าใช้จ่ายที่โตตามปริมาณมากที่สุดคือ SES inbound (≈ $0.19 / 1,000 ฉบับ) ถ้ารัน inbound MTA เอง (Postfix/Haraka + Rspamd บน t4g.small ≈ $15/เดือน) จะคุ้มเมื่อเมลเข้าเกิน ≈ 80,000 ฉบับ/เดือน ต่ำกว่านั้น SES ถูกกว่าและไม่มีภาระดูแล (ดู [ADR-001](decisions.md#adr-001))

---

## สิ่งที่ดีไซน์นี้ตัดออกเพื่อประหยัด

| ตัดออก / เปลี่ยน | ประหยัดได้ประมาณ |
|---|---|
| ไม่ใช้ NAT Gateway (Lambda อยู่นอก VPC, gateway อยู่ public subnet + gateway endpoints ฟรี) | ≈ $43/เดือน + ค่า data processing |
| ไม่ใช้ SES Mail Manager (ใช้ receipt rules แบบเดิม) | $50/เดือน ต่อ endpoint |
| ไม่ใช้ OpenSearch (ใช้ DynamoDB filter → SQLite FTS5 บน S3) | หลักร้อย $/เดือน |
| ไม่ใช้ RDS/Aurora (ใช้ DynamoDB on-demand) | ≈ $15+/เดือน ขั้นต่ำ |
| SES à la carte แทน plan Essentials (บัญชีใหม่ตั้งแต่ 21 ก.ค. 2026 เริ่มที่ Essentials: ส่งออก $0.16 vs $0.10 ต่อ 1,000) คุ้มเมื่อส่งเยอะ ที่ < 10,000 ฉบับ/เดือนต่างกันไม่ถึง $0.60 ([ADR-012](decisions.md#adr-012)) | ≈ 37% ของค่าส่งออก |
| Cloudflare DNS แทน Route 53 | $0.50/โดเมน/เดือน + ค่า query |
| HTTP API แทน REST API | ≈ 70% ของค่า API |
| Lambda arm64 (Graviton) + Go | ≈ 20% ของค่า compute + ใช้ memory น้อย |
| SSM Parameter Store แทน Secrets Manager, SSE-S3 แทน KMS CMK | $0.40/secret + $1/key ต่อเดือน |
| S3 lifecycle: Glacier IR สำหรับไฟล์ > 128 KB ที่เก่ากว่า 180 วัน, ลบ `tmp/` ใน 1 วัน | ≈ 80% ของพื้นที่ส่วนที่ย้าย |
| DynamoDB TTL แทน cron job ลบข้อมูล | ลบฟรี ไม่เสีย WCU |
| Local delivery (ส่งหากันในระบบไม่ผ่าน SES) | ค่า SES ทั้งขาออกและขาเข้าของเมลภายใน |
| Gateway บน Spot | ≈ 50–70% ของค่า instance |
| Log retention 14 วัน, ไม่เปิด X-Ray ตลอด | ค่า log ไม่สะสม |

## Guardrails ด้านค่าใช้จ่าย

- AWS Budgets แจ้งเตือนที่ $10 และ $25 ต่อเดือน + Cost Anomaly Detection
- Tag ทุก resource `Project=aws-serverless-mail` เพื่อดูใน Cost Explorer
- บัญชี AWS ใหม่ได้ Free Tier credits สูงสุด $200 ใช้ได้ 6 เดือน ซึ่งน่าจะครอบคลุมช่วงพัฒนาทั้งหมด
