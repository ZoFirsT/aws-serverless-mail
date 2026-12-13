# DNS setup (Cloudflare)

ระบบมีโดเมน 2 ประเภท

| ประเภท | ตัวอย่าง | ใช้ทำอะไร |
|---|---|---|
| **Platform domain** (ตั้งครั้งเดียว) | `example.net` | ที่อยู่ของ webmail/admin (`mail.example.net`) และ gateway (`imap.` / `smtp.`) |
| **Mail domain** (ทุกบริษัท/โดเมนที่เพิ่ม) | `company-a.com` | ที่อยู่อีเมลของผู้ใช้ `alice@company-a.com` |

ผู้ใช้ทุกโดเมนเข้า webmail ที่ `https://mail.example.net` แล้ว login ด้วยอีเมลเต็ม (แบบเดียวกับ Mailu ที่มี hostname เดียวแต่รองรับหลายโดเมน)

> **กฎสำหรับ Cloudflare**: ทุก record ในเอกสารนี้ต้องเป็น **DNS only (เมฆสีเทา)**. CNAME ของ DKIM ที่เปิด proxy จะทำให้ verify ไม่ผ่าน
> และถ้าโดเมนเคยเปิด **Cloudflare Email Routing** ต้องปิดก่อน เพราะ Email Routing จะยึด MX record ไว้

---

## 1. Mail domain: record ที่ต้องตั้งต่อโดเมน

ค่าจริง (DKIM tokens) ระบบจะแสดงในหน้า admin หลังเพิ่มโดเมน พร้อมไฟล์ BIND zone ให้ import ได้ทันที

| # | Type | Name | Content | หน้าที่ |
|---|---|---|---|---|
| 1 | MX | `@` | `inbound-smtp.ap-southeast-1.amazonaws.com` (priority 10) | รับเมลเข้าผ่าน SES |
| 2 | TXT | `@` | `v=spf1 include:amazonses.com ~all` | SPF ของโดเมนหลัก |
| 3 | CNAME | `{token1}._domainkey` | `{token1}.dkim.amazonses.com` | Easy DKIM (verify โดเมน + เซ็นเมล) |
| 4 | CNAME | `{token2}._domainkey` | `{token2}.dkim.amazonses.com` | 〃 |
| 5 | CNAME | `{token3}._domainkey` | `{token3}.dkim.amazonses.com` | 〃 |
| 6 | MX | `bounce` | `feedback-smtp.ap-southeast-1.amazonses.com` (priority 10) | Custom MAIL FROM (SPF alignment) |
| 7 | TXT | `bounce` | `v=spf1 include:amazonses.com ~all` | SPF ของ MAIL FROM |
| 8 | TXT | `_dmarc` | `v=DMARC1; p=none; rua=mailto:dmarc@company-a.com; adkim=s` | DMARC (เริ่มที่ `p=none` → `quarantine` เมื่อรายงานสะอาด) |

**ทำไมต้องมีครบ 8 record**
- Gmail/Yahoo/Outlook บังคับให้ผู้ส่งผ่าน SPF + DKIM + DMARC แบบ align. Record #3–5 ทำให้ DKIM align กับ `company-a.com` และ #6–7 ทำให้ SPF align ผ่าน `bounce.company-a.com`
- ถ้าโดเมนมีบริการอื่นส่งเมลในนามโดเมนด้วย (เช่น ระบบ marketing) ให้รวม SPF เป็น record เดียว เช่น `v=spf1 include:amazonses.com include:other.example ~all`
- เมื่อแน่ใจว่าทุกระบบส่งผ่าน SES แล้ว เปลี่ยน `~all` เป็น `-all`

### Optional (Phase 2–3)

| Type | Name | Content | หน้าที่ |
|---|---|---|---|
| SRV | `_imaps._tcp` | `0 1 993 imap.example.net` | ให้แอปเมลค้นหา IMAP server เอง (RFC 6186) |
| SRV | `_submissions._tcp` | `0 1 465 smtp.example.net` | SMTP submission (implicit TLS) |
| SRV | `_submission._tcp` | `0 1 587 smtp.example.net` | SMTP submission (STARTTLS) |
| TXT | `_mta-sts` | `v=STSv1; id=2026120101` | MTA-STS (ต้องมีไฟล์ policy ที่ `https://mta-sts.company-a.com`) |
| TXT | `_smtp._tls` | `v=TLSRPTv1; rua=mailto:tlsrpt@company-a.com` | รายงานปัญหา TLS |

---

## 2. Platform domain: ตั้งครั้งเดียว

| Type | Name | Content | หน้าที่ |
|---|---|---|---|
| CNAME | `mail` | `dxxxxxxxxxxxx.cloudfront.net` | webmail + admin + API |
| CNAME | `_xxxxxxxx.mail` | `_yyyyyyyy.acm-validations.aws` | validate ใบรับรอง ACM ของ CloudFront |
| A | `imap`, `smtp` | Elastic IP ของ gateway | Phase 2 |
| AAAA | `imap`, `smtp` | IPv6 ของ gateway (ฟรี) | Phase 2 (ไม่บังคับ) |

ถ้า platform domain ใช้รับ-ส่งเมลด้วย ให้ตั้ง record ทั้ง 8 ตัวในข้อ 1 เพิ่ม

---

## 3. Auto-setup ด้วย Cloudflare API (ตัวเลือก)

1. Cloudflare Dashboard → My Profile → API Tokens → Create Token
2. Permission: **Zone → DNS → Edit**, Zone Resources: **เฉพาะ zone ของโดเมนนั้น**
3. วาง token ในหน้า admin → ระบบเรียก Cloudflare API สร้าง record ทั้งหมดด้วย `proxied: false`
4. ระบบเก็บ token ใน SSM Parameter Store (SecureString) เฉพาะเท่าที่จำเป็น ลบทิ้งได้หลังตั้งเสร็จ

---

## 4. ตรวจสอบด้วยตัวเอง

```bash
dig +short MX company-a.com
dig +short TXT company-a.com
dig +short TXT _dmarc.company-a.com
dig +short MX bounce.company-a.com
dig +short CNAME {token1}._domainkey.company-a.com
```

จากนั้นส่งเมลทดสอบไปที่ mail-tester.com เป้าหมาย 10/10 และเปิด "Show original" ใน Gmail ต้องเห็น `SPF: PASS`, `DKIM: PASS`, `DMARC: PASS`
