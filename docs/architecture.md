# Architecture: AWS Serverless Mail Platform

> ระบบอีเมลหลายโดเมน (multi-domain) สำหรับใช้ในบริษัท มี webmail + admin panel แบบเดียวกับ Mailu/Roundcube
> แต่สร้างบน AWS แบบ serverless/event-driven เพื่อให้ **ค่าใช้จ่ายคงที่ใกล้ 0** และจ่ายตามปริมาณใช้งานจริง
> DNS อยู่บน Cloudflare, ทุกอย่างที่เหลืออยู่บน AWS region `ap-southeast-1` (Singapore)

เอกสารที่เกี่ยวข้อง: [DNS setup](dns-setup.md) · [Cost estimate](cost-estimate.md) · [Decisions (ADR)](decisions.md) · [Roadmap](roadmap.md)

---

## 1. เป้าหมายและขอบเขต

### Functional requirements

| # | ความต้องการ | หมายเหตุ |
|---|---|---|
| F1 | รองรับหลายโดเมนในระบบเดียว | เพิ่มโดเมนจาก admin panel แล้วตั้ง DNS ตามที่ระบบบอก ก็ใช้งานได้ |
| F2 | บัญชีผู้ใช้แยกตามโดเมน | login ด้วยอีเมลเต็ม `alice@company-a.com` ผู้ดูแลโดเมน A มองไม่เห็นโดเมน B |
| F3 | Webmail | 3-pane แบบ Roundcube: folders, อ่าน/เขียน/ตอบ/ส่งต่อ, ไฟล์แนบ, ค้นหา, ติดดาว, ลาก-วาง |
| F4 | Admin panel | Super admin (ทั้งระบบ) / Domain admin (เฉพาะโดเมน) / User (ตั้งค่าตัวเอง) |
| F5 | Alias, catch-all, alias domain, forwarding, auto-reply, quota | แนวคิดเดียวกับ Mailu |
| F6 | รับ-ส่งเมลกับภายนอกได้จริงและไม่ตกถังสแปม | SPF + DKIM + DMARC ผ่านและ align ทุกโดเมน |
| F7 | ใช้กับแอปเมล (Thunderbird, iOS Mail, Outlook) | Phase 2: IMAP + SMTP submission gateway |

### Non-functional requirements

| # | ความต้องการ | เป้า |
|---|---|---|
| N1 | ค่าใช้จ่าย | ค่าคงที่ต่อเดือนต่ำมาก (ไม่มี server เปิดทิ้งใน Phase 1) จ่ายตามปริมาณ |
| N2 | Latency (จากไทย) | เปิด inbox < 500 ms (p95), เมลเข้าแสดงใน inbox < 10 s |
| N3 | Durability | เมลไม่หาย: raw MIME บน S3 (11 nines), DynamoDB PITR, S3 versioning |
| N4 | Security | tenant isolation, MFA, HTML sanitize, least-privilege IAM, ไม่มี long-lived keys |
| N5 | Ops | ไม่มี OS ให้ patch ใน Phase 1, IaC 100%, deploy ผ่าน CI |

### Out of scope (อย่างน้อยในเวอร์ชันแรก)
- ปฏิทิน/รายชื่อแบบ CalDAV/CardDAV, POP3, Exchange ActiveSync
- รัน MTA ของตัวเองบน port 25 (ดู [ADR-001](decisions.md#adr-001))

---

## 2. ภาพรวมสถาปัตยกรรม

```mermaid
flowchart LR
    ext["MTA ภายนอก<br/>Gmail · Outlook · ฯลฯ"]
    browser["ผู้ใช้ผ่านเบราว์เซอร์<br/>Webmail + Admin"]
    mua["แอปเมล<br/>Thunderbird · iOS · Outlook"]

    subgraph CF["Cloudflare"]
        dns[("DNS<br/>MX · SPF · DKIM · DMARC")]
    end

    subgraph AWS["AWS ap-southeast-1"]
        subgraph EDGE["Mail edge (managed)"]
            sesin["SES Receiving<br/>receipt rule + spam/virus scan"]
            sesout["SES Sending<br/>Easy DKIM + config set"]
        end
        subgraph WEB["Web tier"]
            cfront["CloudFront"]
            s3web[("S3: React SPA")]
            apigw["API Gateway<br/>HTTP API + JWT authorizer"]
            cognito["Cognito User Pool<br/>Lite tier"]
        end
        subgraph CORE["Event-driven core (Lambda arm64)"]
            sns["SNS"]
            sqsin["SQS inbound + DLQ"]
            ingest["λ ingest"]
            api["λ api (Lambdalith)"]
            sqsout["SQS outbound + DLQ"]
            sender["λ sender"]
            events["λ events"]
            sfn["Step Functions<br/>domain onboarding"]
        end
        subgraph DATA["Data"]
            s3mail[("S3 mail store<br/>raw MIME + parsed JSON")]
            ddb[("DynamoDB<br/>single-table, on-demand")]
        end
        gw["EC2 t4g Spot<br/>IMAP + SMTP submission<br/>(Phase 2)"]
    end

    ext -->|"SMTP :25"| sesin
    sesin -->|"S3 action"| s3mail
    sesin -->|"notification"| sns
    sns --> sqsin
    sqsin --> ingest
    ingest --> ddb
    ingest --> s3mail
    browser --> cfront
    cfront --> s3web
    cfront -->|"/api/*"| apigw
    apigw --> api
    browser -.->|"sign-in (SRP)"| cognito
    api --> ddb
    api --> s3mail
    api --> sqsout
    sqsout --> sender
    sender --> sesout
    sesout -->|"SMTP"| ext
    sesout -->|"delivery events"| events
    api --> sfn
    sfn -.->|"ตรวจ DNS / SES identity"| dns
    mua -->|"IMAPS 993 / SMTPS 465"| gw
    gw --> ddb
    gw --> s3mail
    gw --> sqsout
```

### หลักการออกแบบ 6 ข้อ

1. **ให้ AWS ทำส่วนที่ยากและเสี่ยงที่สุดของอีเมล**: SES รับ/ส่ง SMTP กับโลกภายนอก จัดการ IP reputation, TLS, DKIM signing และสแกน spam/virus ให้ เราเขียนเฉพาะ logic ของ mailbox
2. **Event-driven + queue ทุกจุดที่เป็นงานเบื้องหลัง**: SES → SNS → SQS → Lambda มี retry, DLQ, idempotency ไม่มีเมลหายแม้ Lambda error
3. **Raw MIME บน S3 คือ source of truth**: DynamoDB เก็บแค่ metadata/index ถ้า metadata พังสามารถ rebuild จาก S3 ได้
4. **ไม่มี idle cost ใน Phase 1**: ไม่มี EC2, ไม่มี NAT Gateway, ไม่มี RDS, ไม่มี OpenSearch, ไม่มี KMS CMK
5. **One sync primitive**: ทุกการเปลี่ยนแปลงใน mailbox เพิ่ม `modseq` ของผู้ใช้ ใช้ร่วมกันทั้ง webmail (delta sync) และ IMAP (CONDSTORE)
6. **Tenant = domain**: ทุก request ตรวจ `domain` ของ principal กับ resource เสมอ (ทดสอบ IDOR อัตโนมัติ)

---

## 3. Components

| Component | AWS service | หน้าที่ | เหตุผลด้านต้นทุน/ประสิทธิภาพ |
|---|---|---|---|
| Inbound MTA | SES Receiving (receipt rules) | รับ SMTP จาก MX, สแกน spam/virus, ตรวจ SPF/DKIM/DMARC, เก็บลง S3 | จ่ายต่อฉบับ ไม่มีค่าคงที่ (Mail Manager มีค่า endpoint $50/เดือน จึงไม่ใช้) |
| Outbound MTA | SES Sending (SESv2 API) | DKIM sign, ส่งออก, รายงาน bounce/complaint | ไม่ต้องขอปลด port 25, IP pool ที่ AWS ดูแล reputation |
| Mail store | S3 Standard + lifecycle | raw `.eml`, `parsed.json`, ไฟล์แนบชั่วคราว | ไฟล์ > 128 KB อายุ > 180 วันย้ายไป Glacier Instant Retrieval ถูกลง ~80% |
| Metadata/index | DynamoDB on-demand | domains, users, aliases, folders, message index, settings | ไม่มี idle cost, ms latency, TTL ลบข้อมูลหมดอายุฟรี |
| Queues | SNS + SQS (+ DLQ) | decouple ingest/send, retry, กันโหลดพุ่ง | อยู่ใน always-free tier |
| Compute | Lambda (Go, arm64) | ingest, api, sender, events, domains, janitor | Graviton ถูกกว่า x86 ~20%, Go cold start สั้นและใช้ RAM น้อย |
| API | API Gateway HTTP API | routing + JWT authorizer + throttling | ถูกกว่า REST API ~70% |
| Web hosting | S3 + CloudFront (OAC) | React SPA + reverse proxy `/api/*` (โดเมนเดียว ไม่มี CORS) | CloudFront always-free 1 TB/เดือน |
| Auth | Cognito User Pool (Lite) | login, MFA TOTP, reset password | ฟรีถึง 10,000 MAU |
| Workflows | Step Functions Standard | domain onboarding (รอ DNS + verify) | wait state ไม่คิดตามเวลา, 4,000 transitions/เดือนฟรี |
| Secrets | SSM Parameter Store (SecureString) | Cloudflare API token (ถ้าเปิด auto-DNS) | ฟรี (Secrets Manager คิด $0.40/secret/เดือน) |
| Notifications (Phase 2) | SNS + SQS + Lambda (Web Push) | แจ้งเตือนเมลใหม่แม้ปิดเว็บ | ≈ $0, ไม่อยู่บนเส้นทางรับเมล |
| Protocol gateway (Phase 2) | EC2 t4g.nano Spot + Elastic IP | IMAP4rev1/IDLE + SMTP submission (Go) | stateless จึงใช้ Spot ได้ ประมาณ $6/เดือนรวม IPv4 |
| Observability | CloudWatch Logs/Metrics/Alarms, Budgets | log JSON, EMF metrics, alarm DLQ/bounce rate | log retention 14 วัน, ไม่เปิด X-Ray ตลอดเวลา |

---

## 4. Inbound flow (รับเมล)

```mermaid
sequenceDiagram
    autonumber
    participant X as MTA ภายนอก
    participant SES as SES Receiving
    participant S3 as S3 mail store
    participant Q as SNS → SQS
    participant I as λ ingest
    participant D as DynamoDB
    X->>SES: SMTP (STARTTLS) MAIL FROM / RCPT TO / DATA
    SES->>SES: spam + virus scan, SPF / DKIM / DMARC
    SES-->>X: 250 OK
    SES->>S3: PutObject inbound/{sesMessageId}
    SES->>Q: notification (envelope recipients + verdicts + S3 key)
    Q->>I: batch ≤ 10 messages
    I->>D: idempotency ING#{sesMessageId}
    I->>D: resolve ADDR#{rcpt} → user / alias / catch-all
    I->>S3: parse MIME ครั้งเดียว → put parsed.json
    loop ทุก mailbox ปลายทาง
        I->>D: allocate UID (folder.uidNext + 1)
        I->>D: TransactWrite message + counters + quota + modseq
    end
    I-->>Q: ack (ReportBatchItemFailures เฉพาะตัวที่ error)
```

**รายละเอียดสำคัญ**

- **Receipt rule เดียวสำหรับทุกโดเมน** (ไม่ระบุ recipient) เปิด `ScanEnabled=true` มี action เดียวคือ S3 + SNS topic เพิ่มโดเมนใหม่ไม่ต้องแก้ rule การกรองว่าโดเมน `ACTIVE` หรือไม่ทำใน ingest
- **Envelope recipients** (รวม BCC) มาจาก `receipt.recipients` ใน notification ไม่ได้มาจาก header
- **ผู้รับไม่มีอยู่จริง**: SES ปฏิเสธที่ระดับ SMTP ไม่ได้ ingest จะเรียก `SendBounce` (5.1.1) **เฉพาะเมื่อ SPF = PASS และ DMARC ≠ FAIL** นอกนั้นทิ้งเงียบๆ เพื่อไม่ให้เกิด backscatter ([ADR-008](decisions.md#adr-008))
- **Virus = FAIL** ลบ object ทันที (ผลตรวจคงที่ จึง retry ได้ปลอดภัย), **Spam = FAIL หรือ DMARC = FAIL** ส่งเข้า Junk
- **ไม่มีผู้รับในระบบ** (โดเมนของ workload อื่นหรือผู้รับไม่มีอยู่จริง): ไม่ลบทันที เพราะ retry อาจยังต้องใช้ แต่ติด tag `unrouted=true` ให้ lifecycle ลบใน 30 วัน ถ้าภายหลังส่งเข้ากล่องได้จะถอด tag
- **Bounce ไม่เกิน 1 ครั้งต่อเมล**: จองด้วย `BNC#{sesMessageId}` ก่อนเรียก `SendBounce` แยกตามโดเมน ใช้ `MAILER-DAEMON@<โดเมนนั้น>` และระบุที่อยู่ที่ผู้ส่งใช้จริง (ไม่เปิดเผยว่า alias ชี้ไปกล่องไหน)
- **ความทนทาน**: ingest ตรวจว่า object ต้องเป็น `inbound/{messageId}` ของ bucket เราเท่านั้น, error ชั่วคราวให้ SQS retry (5 ครั้ง แล้วเข้า DLQ ซึ่งมี alarm ส่งอีเมล), ใกล้หมดเวลา Lambda ก็คืน record ที่เหลือ, ingest รันพร้อมกันได้ 2 ตัว (memory 1024 MB)
- **Dedupe**: SES เขียน object เดียวต่อฉบับไม่ว่าผู้รับกี่คน ทุก mailbox อ้างถึง object เดียวกันผ่าน `BLOB#` refcount
- **Filters (Sieve-lite)**: เงื่อนไข from/to/subject/header → move/flag/forward/discard ทำงานก่อนเขียน message
- **Auto-reply (#23)** ตาม RFC 3834 (`internal/autoreply`): หลังส่งเมลใหม่เข้า Inbox สำเร็จ (ไม่ใช่การส่งซ้ำ) ingest ถาม `Responder` ซึ่งทำตามลำดับ:
  1. อ่าน `SET#vacation` ของผู้ใช้ ต้องเปิดอยู่และอยู่ในช่วงวันที่
  2. `Skip` ตอบเฉพาะเมลที่ **DMARC ผ่าน** และไม่ใช่สแปมหรือไวรัส เพราะข้อความตอบกลับไปที่ From ที่โดเมนรับรองแล้ว ผู้ส่งจึงชี้ข้อความตอบกลับไปหาคนอื่นไม่ได้ (เดิมใช้ SPF ของ Return-Path ซึ่งผู้โจมตีตั้งได้เอง) และไม่ตอบเมลต่อไปนี้:
     - Return-Path ว่าง (bounce) หรือเป็นของโปรแกรมหรือบริการส่งเมลมวลชน (`noreply`, `mailer-daemon`, `bounces+…`, `owner-*`, `*-request` ฯลฯ) และใช้กฎเดียวกันกับ From
     - เมลอัตโนมัติ เมลมวลชน หรือรายงานการส่ง (`Auto-Submitted`, `Precedence`, `List-*`, `X-Auto-Response-Suppress`, `multipart/report`)
     - เมลที่มี From มากกว่า 1 ที่อยู่
     - เมลที่ไม่ได้ใส่ที่อยู่ของผู้รับใน To หรือ Cc
     - เมลจากตัวผู้ใช้เอง
  3. สร้างข้อความตอบกลับและตรวจ (`Validate`) แล้วตรวจว่าผู้ใช้มีสิทธิ์ส่งในนามที่อยู่นั้น (`MaySendAs`) เช่น ที่อยู่แบบ catch-all ส่งไม่ได้ ทั้งหมดนี้ทำก่อนจองผู้ส่ง
  4. `ClaimAutoReply` จองผู้ส่ง (`VAC#{userId}` / sha256 ของที่อยู่, TTL 4 วัน)
  5. `CountAutoReply` นับในตัวนับของตัวเอง (`ARC#{userId}` / วัน) ไม่เกิน 50 ฉบับต่อวัน แยกจากโควตาส่งปกติ เพื่อไม่ให้เมลที่เข้ามากินโควตาของผู้ใช้
  6. ใส่ใน outbox ถ้าเกินเพดานหรือใส่คิวไม่สำเร็จ จะคืนการจอง

  ข้อความตอบกลับ:
  - หัวเรื่องเป็นของผู้ใช้ หรือ "Automatic reply" **ไม่ใส่หัวเรื่องของเมลที่เข้ามา** เพราะผู้ส่งเลือกหัวเรื่องเองได้
  - มี `In-Reply-To`/`References` เฉพาะ ID ที่รูปแบบปลอดภัย และ `Auto-Submitted: auto-replied` กับ `X-Auto-Response-Suppress: All`

  sender ตรวจงาน (`Job.Auto`) ซ้ำเหมือนทุกงาน และรับเฉพาะงานที่มีผู้รับ 1 คนและมี header `Auto-Submitted` จริง ไม่เก็บสำเนาใน Sent และไม่สร้างรายงานส่งไม่ถึง

  ข้อจำกัด:
  - SES ส่งด้วย envelope sender ว่าง (null) ตามที่ RFC แนะนำไม่ได้ ข้อความตอบกลับที่ตีกลับจึงนับในชื่อเสียงผู้ส่ง เงื่อนไข DMARC และเพดานรายวันช่วยจำกัดผลกระทบ
  - การตอบกลับยืนยันว่าที่อยู่นั้นมีอยู่จริง (ธรรมชาติของ auto-reply)

  ถ้าตอบกลับไม่สำเร็จ จะบันทึก log เป็นคำเตือนเท่านั้น ไม่ทำให้การรับเมลล้มเหลว ค่าตั้งอ่านผ่าน `GET /api/settings/vacation` (webmail) และบันทึกผ่าน `PUT` (mailbox function)
- **Forwarding ไปภายนอก (#23)** (`internal/forwarding`): ผู้ใช้ตั้งที่อยู่ปลายทางได้ 1 ที่
  - **ยืนยันที่อยู่ก่อนใช้:**
    - `PUT /api/settings/forwarding` (mailbox function) ส่งรหัส 8 หลักทาง outbox (`Job.Confirm`) ไปที่อยู่นั้น ปฏิเสธที่อยู่บนโดเมนของแพลตฟอร์มเองและที่อยู่แบบ `[IP]` sender ส่งงานชนิดนี้เฉพาะไปที่อยู่ที่รอการยืนยันของผู้ใช้คนนั้น
    - ส่งรหัสได้ไม่เกิน 5 ครั้งต่อวัน (`FWS#`)
    - store เก็บรหัสเป็น hash อายุ 1 ชั่วโมง นับทุกครั้งที่กรอกแบบ atomic ได้สูงสุด 5 ครั้ง และใช้ได้ครั้งเดียว
    - `POST …/verify` ยืนยันรหัส `DELETE` หยุดการส่งต่อ และ `GET` (webmail) อ่านค่า
  - **ingest ส่งต่อเฉพาะเมลที่** เข้า Inbox และ **DMARC ผ่าน** สแปมผ่าน ไม่ใช่ไวรัส (ดูจาก verdict ของ receipt ไม่ใช่ header) เพราะสำเนาออกไปในนามโดเมนของผู้ใช้ จึงไม่ส่งต่อเมลปลอม และกันวนได้สองชั้น: marker ของผู้ใช้ (`X-Mailbox-Forwarded`, ไม่เก็บที่อยู่) และ From ที่เป็นที่อยู่ของผู้ใช้เอง ซึ่งสำเนาที่ส่งต่อมีเสมอแม้ปลายทางจะตัด marker ออก
  - **กันส่งต่อซ้ำ:** จองด้วย SES message ID (`FWD#`, 7 วัน) ซึ่งผู้ส่งเลือกเองไม่ได้ และนับไม่เกิน 200 ฉบับต่อวัน (`FWC#`) หลังแก้ header สำเร็จ ถ้าไม่ได้ใส่คิว จะคืนการจอง
  - **`Rewrite`:**
    - อ่าน header ทีละบรรทัดแบบเดียวกับตัวอ่านเมลจริง (LF มีหรือไม่มี CR นำหน้า, จบที่บรรทัดว่างแรก)
    - ปฏิเสธ NUL, CR เดี่ยว, field ที่ต้องมีอันเดียวแต่ซ้ำ และ header เกิน 256 KB
    - ตัด header ของ hop เดิม ลายเซ็นที่จะพัง, Bcc, Message-ID และคำขอใบตอบรับทิ้ง
    - ตั้ง From เป็น `"<ผู้ส่งเดิม> via <โดเมน>" <ที่อยู่ของผู้ใช้>` และ Reply-To เป็นผู้ส่งเดิม
    - เก็บ body ไว้ทุกไบต์
  - SES ส่งด้วย MAIL FROM ของเราและเซ็น DKIM ด้วยโดเมนของผู้ใช้ DMARC จึงผ่านโดยไม่ต้องทำ SRS
  - **sender:** รับงาน `Job.Forward` เฉพาะที่มีผู้รับ 1 คน เป็นที่อยู่ที่ยืนยันแล้วของผู้ใช้คนนั้น (อ่านจาก store ทุกครั้ง) และไม่ใช่โดเมนที่แพลตฟอร์มดูแล ไม่เก็บสำเนาใน Sent และไม่สร้างรายงานส่งไม่ถึง
  - **ชื่อแฝงที่ส่งต่อไปโดเมนอื่น** ของ super admin ยังถูกข้ามอยู่ (รายการรอทดสอบ)
- **Thai charset**: รองรับ TIS-620 / windows-874 ที่ระบบเมลไทยรุ่นเก่ายังส่งมา แปลงเป็น UTF-8 ตอน parse

---

## 5. Outbound flow (ส่งเมล)

```mermaid
sequenceDiagram
    autonumber
    participant B as Webmail
    participant A as λ api
    participant S3 as S3
    participant Q as SQS outbound
    participant W as λ sender
    participant SES as SES Sending
    participant E as λ events
    B->>A: POST /api/uploads (ขอ presigned URL)
    B->>S3: PUT ไฟล์แนบ → tmp/ (lifecycle 1 วัน)
    B->>A: POST /api/send {identity, to, cc, bcc, html, attachments}
    A->>A: ตรวจสิทธิ์ From/alias, rate limit, ขนาด, จำนวนผู้รับ
    A->>Q: enqueue
    A-->>B: 202 Accepted (อยู่ใน Sent สถานะ queued)
    Q->>W: message
    W->>W: build MIME (Message-ID, References, text + html)
    alt ผู้รับอยู่ในระบบเดียวกัน
        W->>W: local delivery ผ่าน code path เดียวกับ ingest
    else ผู้รับภายนอก
        W->>SES: SendEmail Raw + ConfigurationSet + tags
    end
    W->>S3: เก็บ raw ของ Sent
    SES-->>E: Delivery / Bounce / Complaint (EventBridge)
    E->>E: อัปเดตสถานะ, สร้าง DSN เข้า Inbox ผู้ส่ง, suppression
```

**Guardrails** (สำคัญมาก เพราะทุก tenant ใช้ SES account เดียวกัน บัญชีที่โดนแฮ็กบัญชีเดียวอาจทำให้ SES ของทั้งระบบโดนระงับ)

- From ต้องเป็นอีเมลของผู้ใช้หรือ alias ที่ได้สิทธิ์ `sendAs`
- โควตาส่งต่อผู้ใช้/ต่อวัน และต่อโดเมน/ต่อวัน (counter ใน DynamoDB ที่มี TTL)
- จำนวนผู้รับต่อฉบับ ≤ 50, ขนาด ≤ 25 MB (SES รองรับสูงสุด 40 MB)
- λ events คำนวณ bounce/complaint rate ต่อโดเมน ถ้าเกินเกณฑ์ ระงับการส่งของโดเมนนั้นอัตโนมัติ และแจ้ง super admin
- SQS → sender ตั้ง reserved concurrency ไม่ให้เกิน SES max send rate
- **Local delivery shortcut**: ส่งหากันภายในระบบไม่ผ่าน SES ประหยัดทั้งค่าส่งและค่ารับ เร็วกว่า

**การทำงานจริง (`internal/outbound`, #19)**

- **Infra (`MailOutbound`, `MailApi`):**
  - `POST /api/send` เสิร์ฟโดย `λ submit` (role ของตัวเอง): อ่านตาราง, `UpdateItem` เฉพาะ `SNDC#*`, `PutItem`/`UpdateItem` เฉพาะ `SNDK#*` (idempotency key), `s3:PutObject` เฉพาะ `outbound/*` และ `envelopes/*` (role เดียวที่เขียนได้ sender จึงเชื่อ envelope ได้), `sqs:SendMessage` เฉพาะคิว outbound ค่าโควตาเริ่มต้นคือผู้ใช้ละ 200 และโดเมนละ 1000 ผู้รับต่อวัน
  - คิว `aws-serverless-mail-outbound` (+ DLQ หลังรับ 5 ครั้ง) เรียก `λ sender` ทีละ 5 ฉบับด้วย `maxConcurrency` 2 (ไม่ใช้ reserved concurrency เพราะโควตา concurrency ของ account ยังต่ำ #3)
  - alarm: DLQ มีของ, เมลค้างในคิวเกิน 15 นาที, bounce rate ของ configuration set ≥ 4% และ complaint rate ≥ 0.08% (ต่ำกว่าเกณฑ์ที่ SES เริ่มรีวิว account คือ 5% และ 0.1%)
  - `λ sender`:
    - อ่าน `outbound/*` และ `envelopes/*`, เขียน `parsed/*`
    - เขียนตารางได้เฉพาะสิ่งที่การส่งถึง mailbox ต้องใช้ (`USR#*`, `MID#*`, `BLOB#*`) และ marker `SNT#*` จำกัดด้วย partition จึงแก้ข้อมูลโดเมน ที่อยู่ หรือ principal ที่ `MaySendAs` อ่านไม่ได้
    - ส่งด้วย SES API v2 `SendEmail` แบบ raw (ได้ถึง 40 MB; v1 `SendRawEmail` ได้แค่ 10 MB ไม่พอสำหรับไฟล์แนบ #18) role มี `ses:SendEmail` กับ `ses:SendRawEmail` บน identity ของ account กับ configuration set `aws-serverless-mail` (reputation metrics; event destination มาใน #20) `Destination` คือ envelope รวม Bcc
    - **ข้อจำกัด:** resource ประเภท identity ของ `SendRawEmail` ไม่รองรับ condition key (กรองด้วย tag ไม่ได้) role นี้จึงส่งในนาม identity ของ workload อื่นใน account เดียวกันได้ (ADR-012) สิ่งที่กันไว้คือ `MaySendAs` จากข้อมูลที่ role นี้แก้ไม่ได้ และ envelope ที่มีแต่ λ submit เขียนได้ ทางแก้ต่อไปคือย้ายไปใช้ SES v2 `SendEmail` ซึ่งกรองด้วย tag ได้ หลัง tag identity เก่าแล้ว
  - envelope (มี Bcc) อยู่ที่ `envelopes/` แยกจาก `outbound/` คนที่ดาวน์โหลด raw จึงไม่เห็นว่าใครได้รับอีก
  - `λ api` อ่าน `outbound/*` ได้ด้วย เพื่อดาวน์โหลด raw ของสำเนาใน Sent

- **ส่งในนามใครได้ (`MaySendAs`):** From ต้องเป็น mailbox ของผู้ใช้เอง หรือ alias ที่มีปลายทางเป็น mailbox ของผู้ใช้บนโดเมนเดียวกับ alias และโดเมนต้องเป็น `ACTIVE` สมาชิกทุกคนของ alias ที่แชร์กันส่งในนาม alias นั้นได้ ไม่ตาม alias ซ้อน alias และยังไม่มี field `sendAs` แยก ทั้ง submitter และ sender ตรวจกติกานี้ ถ้าโดเมนถูกระงับหลังเมลเข้าคิว เมลนั้นจึงไม่ถูกส่ง
- **โควตารายวัน (UTC):**
  - นับเป็นจำนวนผู้รับ เก็บใน `SNDC#USR#{userId}` และ `SNDC#DOM#{domain}` (SK = วันที่, TTL 2 วัน)
  - ทั้งสองตัวเพิ่มใน transaction เดียว ถ้าตัวใดเกินจะไม่นับอะไรเลย
  - นับหลังสร้าง MIME สำเร็จแล้ว ถ้าเข้าคิวไม่สำเร็จจะคืนยอด (`RefundSend`, best effort)
  - ค่า limit เป็น 0 แปลว่าห้ามส่งเลย
- **ข้อความ:**
  - ผู้รับไม่เกิน 50 คน และที่อยู่ต้องเป็น ASCII ที่ SES รับได้ (ไม่รับ IDN, IP literal หรือ `#`; local part ไม่เกิน 64, ทั้งที่อยู่ไม่เกิน 254)
  - subject ไม่เกิน 250 ตัวอักษร ชื่อผู้รับหรือผู้ส่งไม่เกิน 64 ตัวอักษร ห้ามมีการขึ้นบรรทัด control character หรือ bidi override และชื่อห้ามมี `=?`
  - text + html ไม่เกิน 1 MiB
  - MIME สร้างด้วย go-message แบบ quoted-printable จึงไม่มีบรรทัดเกิน 998
  - subject และชื่อที่ไม่ใช่ ASCII เข้ารหัสเป็น encoded word สั้นๆ เพื่อให้พับบรรทัดได้
  - Bcc อยู่ใน envelope เท่านั้น ไม่อยู่ใน header
  - Message-ID คือ `<{ulid}@{โดเมนผู้ส่ง}>`
- **คิว:**
  - raw MIME เก็บที่ `outbound/{id}` และ envelope `{id, userId, from, recipients, submittedAt}` เก็บที่ `envelopes/{id}.json` ใน bucket ที่ submitter เขียนได้คนเดียว
  - SQS รับแค่ `{"id"}` คนที่ส่ง message เข้าคิวปลอมได้จึงทำได้มากสุดแค่สั่งส่งเมลที่ submit ไว้แล้วซ้ำ
  - raw เก็บถาวร เพราะสำเนาใน Sent และสำเนาที่ส่งถึงผู้รับในระบบอ้างถึง
  - ถ้าเก็บ object สำเร็จแต่ส่งเข้าคิวไม่สำเร็จ object นั้นจะค้างอยู่ (lifecycle สำหรับกรณีนี้เป็นงานของ PR infra)
- **λ sender ตรวจ job ซ้ำ:** envelope เป็นของ id นี้, ผู้รับเป็นตัวพิมพ์เล็กและผ่านกติกาที่อยู่, From ใน MIME ตรงกับ envelope และ `MaySendAs` ยังผ่าน ถ้าไม่ผ่านจะทิ้ง job พร้อม log
- **λ sender ส่งซ้ำได้อย่างปลอดภัย:**
  - ผู้รับบนโดเมนที่ host อยู่ส่งผ่าน `routing.Resolve` + `Deliver` เส้นเดียวกับ ingest (marker `DLV#{id}`)
  - ที่เหลือส่งผ่าน SES (API v2 `SendEmail` แบบ raw) ครั้งเดียว (marker `SNT#{id}`, ลองเขียน marker ซ้ำได้ถึง 4 ครั้ง) ถ้า crash ระหว่างที่ SES รับเมลไปแล้วกับตอนเขียน marker SES อาจส่งซ้ำได้ (at-least-once)
  - SES ปฏิเสธถาวร (`MessageRejected`, `MailFromDomainNotVerified`) จะไม่ retry แต่ยังเก็บสำเนาใน Sent ไว้
  - error ของ SES เก็บแค่ error code เพราะข้อความ error มีที่อยู่อีเมล
  - สุดท้ายเก็บสำเนาที่อ่านแล้วใน Sent ของผู้ส่ง (`DLV#{id}:sent` จึงไม่ชนกับสำเนาที่ส่งหาตัวเอง)
  - ผู้รับในระบบที่ไม่มีอยู่ (5.1.1) หรือกล่องเต็ม (5.2.2) และผู้รับภายนอกทั้งหมดเมื่อ SES ปฏิเสธตั้งแต่ตอนส่ง (5.7.1 ซึ่งไม่มี event ตามมา) นับลง log (ไม่มีที่อยู่) แล้ว sender ส่ง DSN หนึ่งฉบับต่อเมล (`dsn-{id}-sender`) เข้า Inbox ผู้ส่ง หลังเก็บสำเนาใน Sent ความล้มเหลวอื่นของผู้รับภายนอกได้ DSN จาก λ events
  - ส่ง SES พร้อม message tag `outbound-id={id}` และ marker `SNT#{id}` เก็บ `sesMessageId`, `userId`, `domain`, `recipients` (เฉพาะที่ส่งผ่าน SES) และ `sentAt` ไว้ให้ λ events ถ้า store ปฏิเสธ record นี้ sender log แล้วจบ job (retry จะส่งซ้ำ)

**Delivery events (`internal/sesevents`, `cmd/events`, #20)**

- **ทางเดิน:** configuration set → default event bus ของ EventBridge (Send, Delivery, DeliveryDelay, Bounce, Complaint, Reject) → rule `aws-serverless-mail-ses-events` (source `aws.ses`, 6 ชนิด event และ tag `ses:configuration-set` ของเรา เพราะบัญชี SES ใช้ร่วมกัน) → SQS (queue policy ให้แค่ rule นี้ส่ง, หน่วง 30 วินาทีให้ sender เขียน `SNT#` ทัน) → `λ events` (batch 10, concurrency 2) event ที่ไว้ใจไม่ได้ทิ้งพร้อม log ที่เหลือ retry ทุก 6 นาที สูงสุด 10 ครั้ง (ราว 1 ชั่วโมง เกิน 15 นาทีที่รอ sender) แล้วเข้า DLQ ที่มี alarm event ที่ EventBridge ส่งเข้าคิวไม่ได้ก็ลง DLQ เดียวกัน
- **สิทธิ์ของ λ events:** เขียนตาราง `USR#`, `MID#`, `BLOB#` (สถานะและ report แบบเดียวกับ delivery), `EVT#`, `EVC#`, `AUD#` และ `DOM#` ได้แค่ attribute `status` (ผ่าน `dynamodb:Attributes`) ไม่เขียน `SNT#` S3 เขียนได้แค่ `dsn/*` และ `parsed/*` SNS publish ได้แค่ alarm topic
- **ตรวจก่อนทำ:** source ต้องเป็น `aws.ses`, มี tag `outbound-id` ที่ `SNT#` รู้จัก และ `mail.messageId` ตรงกับ `sesMessageId` ใน `SNT#` เชื่อแค่สิ่งที่ `SNT#` บันทึก: ผู้รับที่ไม่อยู่ใน `recipients` ถูกตัดทิ้ง วันที่ใช้นับคือ `sentAt` และ record ที่เขียนก่อนมี #20 (ไม่มี `recipients`) ทำให้ event ถูกทิ้ง ถ้า `SNT#` หรือสำเนาใน Sent ยังไม่มีภายใน 15 นาทีหลังส่ง ให้ retry (sender อาจยังเขียนไม่เสร็จ) เกินนั้น หรือ timestamp อยู่ในอนาคต ทิ้ง
- **สถานะบนสำเนาใน Sent:** attribute `delivery` = map ผู้รับ → `{status, at, detail}` โดย status คือ `delayed` < `delivered` < `bounced`/`rejected` < `complained` สถานะที่อ่อนกว่าไม่ทับสถานะที่แรงกว่า (event มาไม่เรียงได้) ทุกการเปลี่ยนขยับ modseq ของ message และของผู้ใช้ใน transaction เดียว (delta sync เห็น) หาสำเนาจาก marker `DLV#{id}:sent` ซึ่งตอนนี้เก็บ `folderId` และ `uid` ด้วย ถ้าผู้ใช้ย้ายหรือลบสำเนาไปแล้ว จะไม่อัปเดต (ข้อจำกัดที่ยอมรับ) `detail` ตัดเหลือบรรทัดเดียว 200 bytes
- **DSN:** bounce (ทุกชนิด) และ reject สร้าง report แบบ RFC 3464 (`multipart/report; report-type=delivery-status`, From `mailer-daemon@<โดเมนผู้ส่ง>`, `Auto-Submitted: auto-replied`, In-Reply-To ฉบับเดิม) เก็บ raw ที่ `dsn/{id}` และ parsed ที่ `parsed/{id}.json` แล้วส่งเข้า Inbox ผู้ส่ง ID ของ report มาจาก hash ของชุดผู้รับที่ล้มเหลว (ไม่ใช่ ID ใน event) จึงส่งครั้งเดียวต่อชุดผู้รับ ข้อความจาก server ปลายทางถูกทำให้เป็นบรรทัดเดียว (part ที่เครื่องอ่านเป็น ASCII) กล่องเต็มหรือถูกลบจะไม่ได้ report
- **อัตราต่อโดเมน:** นับ `EVC#{domain}` / วันที่ส่ง (`sent` = จำนวน `recipients` ใน `SNT#` นับครั้งเดียวต่อเมล, `bounced` = hard bounce ที่ไม่ใช่ suppression list, `complained`) bounce และ complaint นับครั้งเดียวต่อ (ชนิด, SES message, ผู้รับ) ด้วย `EVT#{key}` (TTL 15 วัน) event ปลอมหรือซ้ำจึงดันอัตราได้ไม่เกินจำนวนผู้รับจริง
- **Auto-suspend:** หลัง bounce หรือ complaint ถ้า 7 วันล่าสุดมีผู้รับอย่างน้อย 100 ราย และ bounce ≥ 5% หรือ complaint ≥ 0.3% โดเมนที่ `ACTIVE` จะถูกตั้งเป็น `SUSPENDED` (actor `platform`, audit `domain.update`) แล้วแจ้ง alarm topic เมลที่ค้างคิวของโดเมนนั้นจะไม่ถูกส่ง (`MaySendAs`) ปลดได้โดย super admin
- log เก็บแค่ outbound ID, user ID, ชนิด event และชื่อโดเมน ไม่มีที่อยู่อีเมล

---

## 6. Domain onboarding ("ตั้ง DNS แล้วใช้ได้")

```mermaid
stateDiagram-v2
    [*] --> PENDING_DNS: admin เพิ่มโดเมน (CreateEmailIdentity)
    PENDING_DNS --> VERIFYING: ตั้ง DNS ใน Cloudflare หรือกด auto-setup
    VERIFYING --> ACTIVE: DKIM และ MAIL FROM ผ่าน, MX SPF DMARC ถูกต้อง
    VERIFYING --> FAILED: เกิน 72 ชั่วโมง
    FAILED --> VERIFYING: กดตรวจใหม่
    ACTIVE --> SUSPENDED: super admin ระงับ หรือ bounce rate สูง
    SUSPENDED --> ACTIVE: ปลดระงับ
```

1. Super admin กรอกชื่อโดเมน (`POST /admin/domains`) → `λ admin-domains` เรียก `CreateEmailIdentity` (Easy DKIM RSA-2048, tag `managed-by=aws-serverless-mail`) + `PutEmailIdentityMailFromAttributes` (`bounce.<domain>`) ก่อน แล้วจึงบันทึกโดเมนเป็น `PENDING_DNS` พร้อม DKIM token SES ต้องมาก่อน: IAM ไม่ให้อ่าน identity ที่ไม่มี tag ของเรา แม้ identity นั้นยังไม่มีอยู่ (ได้ AccessDenied ไม่ใช่ NotFound) การสร้างจึงเป็นวิธีเดียวที่รู้ว่าชื่อว่าง ถ้า SES มี identity ของชื่อนี้ที่ไม่ใช่ของเรา (เช่นของ workload อื่นใน account) ได้ 409 และไม่มีอะไรถูกบันทึก ถ้าเป็น identity ของเราจากครั้งก่อน ระบบใช้ต่อ ชื่อ `bounce.<โดเมนที่ host อยู่>` (MAIL FROM ของโดเมนนั้น) ถูกปฏิเสธ ถ้าบันทึก DKIM token ไม่สำเร็จ ให้เรียก `POST /admin/domains/{d}/identity` ซ้ำ
   - นอกจากตัวตรวจอัตโนมัติ (ข้อ 4) super admin เปลี่ยนเป็น `ACTIVE` เองด้วย `PATCH /admin/domains/{d}` ได้เมื่อ DKIM ของ identity นั้นเองเป็น `SUCCESS` และมี DKIM token ในตารางแล้วเท่านั้น (ไม่ใช้ `VerifiedForSendingStatus` เพราะ subdomain ได้สถานะนี้จากโดเมนแม่ที่ verify แล้วโดยไม่ต้องตั้ง DNS เอง)
2. UI แสดงตาราง DNS records พร้อมปุ่ม copy และปุ่มดาวน์โหลดไฟล์ **BIND zone** (Cloudflare import ได้ในคลิกเดียว)
3. **ตัวเลือก auto-setup**: วาง Cloudflare API token (สิทธิ์ `Zone.DNS:Edit` เฉพาะ zone นั้น) ระบบสร้าง record ให้ทั้งหมด (`proxied=false`) แล้วลบ token ทิ้งได้
4. **ตัวตรวจโดเมน** (#16, [ADR-015](decisions.md#adr-015)): EventBridge เรียก `λ domain-checker` ทุก 5 นาที
   - ตรวจทุกโดเมนที่เป็น `PENDING_DNS` หรือ `VERIFYING`:
     - `GetEmailIdentity`: DKIM ของ identity เอง และสถานะ MAIL FROM
     - MX, SPF และ DMARC ผ่าน DNS-over-HTTPS (Cloudflare) ต้องมี SPF และ DMARC อย่างละหนึ่ง record
   - ผล:
     - ผ่านครบและมี DKIM token → `ACTIVE` ส่งเมลแจ้งคนที่เพิ่มโดเมนและ domain admin
     - ผ่านบางส่วน → `VERIFYING`
     - เกิน 72 ชั่วโมงนับจากที่ตรวจครั้งแรก (`checkingSince`) → `FAILED` ส่งเมลแจ้งคนที่เพิ่มโดเมน
   - super admin กด "ตรวจอีกครั้ง" ได้ (`PATCH {"status":"VERIFYING"}`) และนาฬิกาจะเริ่มนับใหม่ ปุ่มเปิดใช้งานเองยังใช้ได้เหมือนเดิม
   - ทุกการเปลี่ยนอยู่ใน audit log (actor `domain-checker`) และ log ไม่มีชื่อโดเมนหรืออีเมล
5. รายละเอียด record ทั้งหมด: [dns-setup.md](dns-setup.md)
6. **Alias domain**: super admin ใช้ `PATCH /admin/domains/{d}` กับ `{"aliasOf": "<primary>"}` (`""` = กลับเป็นโดเมนปกติ) เมลถึง `name@d` จะไปที่ `name@<primary>`
   - เปลี่ยนเป็น alias ได้เฉพาะโดเมนที่ไม่มีกล่องจดหมาย ไม่มี alias และไม่มีโดเมนอื่นชี้มาหา (409 `domain_in_use`)
   - ปลายทางต้องเป็นโดเมนปกติที่ host อยู่ จึงซ้อนกันได้แค่ชั้นเดียว store ตรวจใน transaction เดียวกัน
   - alias domain ไม่มี catch-all ของตัวเอง และ store ไม่ให้สร้างกล่องจดหมายหรือ alias บน alias domain (เช็ค `#type` ใน transaction เดียวกับการสร้าง) จึงไม่มีที่อยู่ไหนบน alias domain ที่เมลไปผิดที่
   - การเปลี่ยนตรวจ `aliasOf` เดิมด้วย ถ้ามีคนเปลี่ยนไปก่อนจะได้ 409
   - ข้อจำกัดที่รู้: ถ้าทำ `X→B` กับ `B→C` พร้อมกันพอดี อาจได้โซ่ 2 ชั้น เมลถึง X จะ bounce (routing ตามแค่ชั้นเดียว จึงไม่ส่งข้ามไปโดเมนอื่น) แก้ได้โดยตั้ง X ใหม่
   - ยังต้องสร้างด้วย `POST /admin/domains` และต้องตั้ง DNS เหมือนโดเมนปกติ (SES ต้อง verify ก่อนรับเมลได้)
   - routing ส่งเมลเฉพาะเมื่อทั้ง alias domain และปลายทางเป็น `ACTIVE`
7. โดเมนที่เพิ่มก่อนมี admin API (ด้วย `mailctl domain add`) ไม่มี DKIM token ในตาราง ใช้ `mailctl domain dns-sync <domain>` คัดลอก token ของ Easy DKIM และ label ของ MAIL FROM จาก SES (`GetEmailIdentity`, อ่านอย่างเดียว) มาเก็บใน `#META` เพื่อให้ admin API แสดงตาราง DNS ได้

---

## 7. Authentication & multi-tenancy

- **Cognito User Pool (Lite)**: username = อีเมลเต็ม, attribute `custom:domain` (immutable)
- Login ผ่าน SRP จากหน้า login ของเราเอง (custom UI, ไม่ใช้ Hosted UI) → access token → API Gateway JWT authorizer
- `λ api` โหลด principal จาก DynamoDB ด้วย `sub` (cache ใน memory 60 วินาที) ได้ role + domain + status ล่าสุด ระงับหรือลด role แล้วมีผลภายใน 60 วินาที (อายุ cache) โดยไม่ต้องใช้ access token customization (ฟีเจอร์นั้นต้องใช้ tier Essentials)
- **Sign-in guard** (`λ signin-guard`, Pre Token Generation trigger แบบ `V1_0` ซึ่ง tier Lite ใช้ได้): Cognito เรียกหลังตรวจรหัสผ่านและ MFA ผ่านแล้ว และทุกครั้งที่ต่ออายุ token ด้วย refresh token ถ้า Lambda คืน error จะไม่ออก token
  - ปฏิเสธเมื่อไม่มี `SUB#`, ผู้ใช้ไม่ `ACTIVE`, `custom:domain` ไม่ตรงกับ principal, สถานะโดเมนไม่ใช่ `PENDING_DNS`/`VERIFYING`/`ACTIVE`/`FAILED` (domain admin ต้อง login ได้ระหว่าง onboarding) หรืออ่านตารางไม่ได้ (fail closed)
  - ไม่แก้ claim ใดใน token ข้อความที่ client เห็นเป็นข้อความกลางๆ ส่วนเหตุผลลง log พร้อม sub
  - เพราะทำงานหลังตรวจรหัสผ่าน คนที่ไม่รู้รหัสผ่านจึงแยกไม่ออกว่าบัญชีถูกระงับหรือไม่มีอยู่ จึงไม่ใช้ Pre-authentication trigger ซึ่งทำงานก่อนตรวจรหัสผ่านและไม่ทำงานตอน refresh
  - token ที่ออกไปแล้วยังใช้ได้จนหมดอายุ การระงับจึงต้องเช็คใน `λ api` ทุก request ด้วย (ข้อด้านบน) และเรียก `AdminUserGlobalSignOut` ตอนระงับ
- **สร้างผู้ใช้**: admin ใช้ `POST /admin/domains/{d}/users` (§9) operator ใช้ `mailctl user add [--role …]` สร้าง mailbox, Cognito user (`AdminCreateUser`, Cognito ส่งอีเมลเชิญ) และ `SUB#` ส่วน `mailctl user invite` สร้าง login ให้ mailbox ที่ยังไม่มี ลองใหม่เมื่อครั้งก่อนล้ม หรือเปลี่ยน role (ไม่ใส่ `--role` = คง role เดิม) ทั้งสองคำสั่งไม่ปลดการระงับ ต้องมีโดเมนอยู่ก่อน และผูก login กับ mailbox ได้เฉพาะเมื่ออีเมลตรงกัน
- **Roles**: `SUPER_ADMIN` (ทั้งระบบ), `DOMAIN_ADMIN` (เฉพาะโดเมนตัวเอง, กำหนดได้หลายคน), `USER`
- **MFA**: TOTP บังคับ**ทุกคน**ทั้ง pool (`MfaConfiguration: ON`, #49 ตามที่เจ้าของเลือก) Cognito จะพาผู้ใช้ไปตั้ง TOTP ตอน sign-in ครั้งแรก (ขั้น `CONTINUE_SIGN_IN_WITH_TOTP_SETUP`) จึงไม่มีบัญชีไหนได้ token ด้วยรหัสผ่านอย่างเดียว และ admin คนใหม่ไม่โดนล็อก
- **IMAP/SMTP (Phase 2)** ใช้ **app passwords** (argon2id hash ใน DynamoDB) แยกจากรหัสผ่านเว็บ จึงใช้กับ MFA ได้ เพิกถอนได้ทีละเครื่อง แบบ Gmail/Fastmail
- ผู้ใช้ใหม่ได้อีเมลเชิญจาก Cognito ที่ส่งผ่าน SES ด้วยโดเมนของระบบ (context `authMailFrom`, เช่น `no-reply@example.net`) ถ้าไม่ตั้ง จะใช้ผู้ส่งของ Cognito
- **Stack `MailAuth`**: user pool `aws-serverless-mail-users` (ติด tag `Project` เพราะสิทธิ์ cognito-idp ของ operator อิง tag นี้), app client `aws-serverless-mail-web` (SRP อย่างเดียว ไม่มี secret ไม่มี OAuth เขียน `custom:domain` ไม่ได้ ส่วน `email` ต้องอยู่ใน write attributes เพราะ Cognito บังคับให้ required attribute เขียนได้ แต่ `email` เป็น immutable และปิด sign-up อยู่ จึงไม่มีใครแก้ได้), access/ID token 15 นาที (API Gateway เพิกถอน access token ไม่ได้ อายุสั้นจึงจำกัดผลของ token ที่หลุด), refresh token 7 วัน
  - `λ signin-guard` มีสิทธิ์แค่ `dynamodb:GetItem` บนตาราง, timeout 5 วินาที (เพดานของ Cognito)
  - การปฏิเสธเป็น Lambda error โดยตั้งใจ จึงไม่ตั้ง alarm บน Errors แต่ตั้งบน log `sign-in check failed` (อ่านตารางไม่ได้) และ Throttles เพราะสองกรณีนี้ทำให้ทุกคน login ไม่ได้
- **Stack `MailApi`**: HTTP API `aws-serverless-mail-api` ที่มี route `GET/POST/PUT/PATCH/DELETE /api/{proxy+}` ส่งเข้า `λ api` (payload 2.0) path ที่ไม่มี handler ได้ 404 จาก `λ api`
  - ทุก route ผ่าน Cognito JWT authorizer (issuer = user pool, audience = web client) และ `λ api` ตรวจ `client_id`/`iss` ซ้ำอีกชั้น
  - stage `$default` ตั้ง throttle 10 rps, burst 20 (Lambda concurrency ของบัญชียังเป็น 10, #3) และมี alarm เมื่อมี 5xx ตั้งแต่ 5 ครั้งใน 5 นาที
  - access log ของ stage อยู่ที่ `/aws/vendedlogs/aws-serverless-mail-api-access` (เก็บ 90 วัน) บันทึกทุก request รวมถึงที่ authorizer ปฏิเสธ โดยเก็บแค่ requestId, IP, route, status, `sub` และ error ไม่เก็บอีเมล header path หรือ query string
  - throttle เป็นระดับ stage request ที่ token ไม่ผ่านก็นับด้วย ถ้าโดนยิงจะต้องใช้ WAF ซึ่งยังไม่คุ้มสำหรับตอนนี้
  - `λ api` อ่าน `dynamodb:GetItem`/`BatchGetItem`/`Query` บนตาราง (`BatchGetItem` สำหรับรายชื่อผู้ใช้ของ admin ที่รวม `#STATE` กับ `SUB#`) และเขียนได้แยกตาม partition (เงื่อนไข `dynamodb:LeadingKeys` และ `Null`): `PutItem`/`DeleteItem` บน `ADDR#*` และ `ALS#*`, `PutItem` อย่างเดียวบน `AUD#*` (audit log ต่อท้ายได้อย่างเดียว ไม่ทับไม่ลบ) และ `ConditionCheckItem` อย่างเดียวบน `DOM#*` และ `SUB#*` ดังนั้นถ้า `λ api` ซึ่งเป็นตัวที่อ่านและแสดงเมลถูกเจาะ ก็เปลี่ยนสถานะโดเมน, catch-all, mailbox, principal หรือเมลไม่ได้
  - `λ admin-users` (#15, function แยก role แยก) รับเฉพาะ route เขียนผู้ใช้ 3 ตัว อ่านตารางได้ ไม่มีสิทธิ์อ่านเมลใน S3 เขียน `PutItem` บน `ADDR#*` และ `AUD#*`, `PutItem`/`UpdateItem` บน `MBX#*` และ `USR#*`, `UpdateItem`/`ConditionCheckItem` บน `SUB#*` และ `ConditionCheckItem` บน `DOM#*` ไม่มีสิทธิ์ลบอะไรเลย IAM แยกตาม sort key ไม่ได้ และ `USR#{id}` เก็บเมลด้วย role นี้จึงเขียนทับเมลได้ในทางทฤษฎี จึงแยกออกจาก function ที่แตะเนื้อหาเมล Cognito: `AdminCreateUser`/`AdminGetUser`/`AdminUserGlobalSignOut` บน user pool ของโปรเจกต์เท่านั้น และ `s3:GetObject` บน `parsed/*` กับ `inbound/*` (ลิงก์ดาวน์โหลด raw เซ็นด้วยสิทธิ์นี้) ไม่มี `ListBucket` ดังนั้นไฟล์ที่หายไปจะได้ AccessDenied แทน NoSuchKey
  - `λ admin-domains` (#15, function แยก role แยก) รับเฉพาะ route เขียนโดเมน 3 ตัว อ่านตารางได้ ไม่มีสิทธิ์อ่านเมลหรือ Cognito เขียน `PutItem`/`UpdateItem` บน `DOM#*` (ตอนนี้มีแค่ `#META` หลังย้าย entry ออกใน #62, #63), `PutItem` บน `DOMAINS` และ `AUD#*` และ `ConditionCheckItem` บน `ADDR#*` (catch-all ต้องมีอยู่จริง) และ `SUB#*` ไม่มีสิทธิ์ลบ SES: `CreateEmailIdentity`/`TagResource` ได้เฉพาะเมื่อ request มี tag `managed-by=aws-serverless-mail` เท่านั้น และ `GetEmailIdentity`/`PutEmailIdentityMailFromAttributes` ได้เฉพาะ identity ที่มี tag นี้ ข้อจำกัด: IAM แยก `TagResource` ตอนสร้างกับการ tag identity ที่มีอยู่แล้วไม่ได้ role นี้จึงติด tag ให้ identity ของคนอื่นได้ในทางทฤษฎี (โค้ดไม่ทำ และไม่มีสิทธิ์ลบ identity)
  - เว็บเรียก API ผ่าน CloudFront `/api/*` (stack `MailWeb`) จึงไม่ต้องตั้ง CORS ส่วน URL ของ execute-api (output `ApiUrl`) ยังเรียกตรงได้ และมี authorizer ตัวเดียวกันคุ้มกันอยู่
- **Stack `MailWeb`**: CloudFront distribution เดียว ทำให้เบราว์เซอร์เห็นแค่ origin เดียว
  - ค่าเริ่มต้น (`*`) ดึงไฟล์จาก bucket `aws-serverless-mail-web-<account>-<region>` ผ่าน OAC bucket เป็น private, TLS-only และ RETAIN
    - CloudFront Function `aws-serverless-mail-web-spa` เปลี่ยนทุก path ให้เป็น `/index.html` ยกเว้นไฟล์จริง คือทุกอย่างใต้ `/assets/` (asset ที่ไม่มีอยู่จะได้ error ไม่ใช่หน้าเว็บ) และไฟล์ที่รู้จักบน root เช่น `/favicon.svg` route ที่มีจุดอย่าง `/domains/example.net` จึงใช้ได้ ไม่ใช้ custom error page เพราะจะไปทับ 403/404 ของ API
    - bucket ลบไปพร้อม stack เพราะ build ใหม่จาก git ได้ (ถ้า RETAIN ชื่อที่ fix ไว้จะทำให้สร้างใหม่ไม่ได้)
  - `/api/*` ส่งต่อไป HTTP API แบบไม่ cache ส่ง header ทุกตัวยกเว้น `Host` (API Gateway ตอบ 403 ถ้าได้ Host ของคนอื่น) และส่ง `Authorization` ต่อไปได้เพราะปิด cache แล้ว รับทุก method (#15) ไม่ต้องกัน CSRF เพราะ API รับ bearer token ใน header อย่างเดียวและไม่ใช้ cookie
    - policy `aws-serverless-mail-api-security` ใส่ `Cache-Control: no-store` ให้ error ที่ API Gateway สร้างเอง (401 จาก authorizer, 429) โดยไม่ทับ header ของ handler
  - Security headers ชุดเดียวกันใช้กับทั้งสอง behavior (`aws-serverless-mail-web-security` และ `-api-security`)
    - HSTS 2 ปี, `X-Frame-Options: DENY`, `nosniff`, `Referrer-Policy: no-referrer` (กดลิงก์ในเมลแล้วเว็บปลายทางไม่รู้ว่ามาจากไหน), `Permissions-Policy`, COOP
    - CSP: `script-src 'self'` เท่านั้น ส่วน `style-src` ต้องมี `'unsafe-inline'` เพราะ Fluent UI ใส่ style ตอน runtime และเว็บ static สร้าง nonce ไม่ได้ `connect-src` อนุญาตแค่ตัวเองกับ Cognito `img-src` อนุญาต `https:` เพื่อให้กด "แสดงรูป" ได้ ส่วน iframe ของเมล (srcdoc) จะรับ CSP นี้ไปด้วยและแคบลงได้อย่างเดียว **#17 จึงต้องใส่ meta CSP `img-src data: cid:` ใน srcdoc เอง** ไม่งั้น tracking pixel จะโหลดทันที และมี `frame-src 'self'`, `frame-ancestors 'none'`
  - ไฟล์เว็บ: `cdk synth` อัปโหลด `web/dist` ด้วย BucketDeployment สองชุด
    - `assets/*` (ชื่อไฟล์มี hash) ได้ `immutable` 1 ปี
    - ไฟล์อื่นได้ `no-cache` และอัปโหลดทีหลัง แล้ว invalidate `/*`
    - ไม่ prune ไฟล์เก่า เพื่อให้แท็บที่ยังเปิด build เก่าอยู่โหลด asset ได้
    - Lambda ที่ทำการ copy ตั้งชื่อเป็น `aws-serverless-mail-web-deploy`
    - `/config.json` (ไปพร้อมชุด `no-cache`) มี `region`, `userPoolId` และ `userPoolClientId` ซึ่ง CDK ใส่ค่าให้ตอน deploy แอปอ่านไฟล์นี้ตอนเริ่ม build เดียวจึงใช้ได้กับทุก deployment ค่าพวกนี้ไม่ใช่ความลับ (อยู่ในทุก request ของ SRP อยู่แล้ว)
  - โดเมน: context `webDomain` + `webCertificateArn` (GitHub secrets) ใช้ wildcard cert ใน us-east-1 ที่ขอนอก CDK (ดู [deployment](deployment.md)) และกำหนด policy `TLSv1.2_2025` ขึ้นไป ถ้าไม่ตั้งจะใช้ชื่อ `*.cloudfront.net`

---

## 8. Data model (DynamoDB single-table)

ตารางเดียว `aws-serverless-mail-data` (on-demand, PITR, TTL attribute `expiresAt`, Streams แบบ new + old image สำหรับ janitor, deletion protection)

| Entity | PK | SK | ข้อมูลหลัก |
|---|---|---|---|
| Domain | `DOM#{domain}` | `#META` | status, type (`PRIMARY`/`ALIAS`), aliasOf, dkimTokens, mailFrom, limits, catchAll |
| Domain registry | `DOMAINS` | `{domain}` | ไม่มี (มีไว้ให้ list โดเมนทั้งหมดด้วย Query เดียว เขียนใน transaction เดียวกับ `#META`) |
| User (directory entry) | `MBX#{domain}` | `{localpart}` | userId, email, cognitoSub (role/status อ่านจาก `SUB#`, quota/used อ่านจาก `#STATE` จึงไม่มีข้อมูลซ้ำที่ต้อง sync แยก partition จาก `DOM#` เพื่อให้ API ไม่ต้องมีสิทธิ์เขียน `DOM#`) |
| Alias (directory entry) | `ALS#{domain}` | `{localpart}` | email, targets (เขียนใน transaction เดียวกับ `ADDR#` แยก partition จาก `DOM#` เพื่อให้ API ไม่ต้องมีสิทธิ์เขียน `DOM#`) |
| Address lookup | `ADDR#{email}` | `#` | type (`USER`/`ALIAS`), userId หรือ targets[], sendAs[] (hot path ของ ingest: GetItem ครั้งเดียวต่อผู้รับ) |
| Principal lookup | `SUB#{cognitoSub}` | `#` | userId, email, domain, role, status (`ACTIVE`/`SUSPENDED`) อ่านครั้งเดียวรู้ครบ ทั้ง sign-in guard และ `λ api` |
| User state | `USR#{userId}` | `#STATE` | email, modseq, usedBytes, quotaBytes, cognitoSub (เขียนใน transaction เดียวกับ `SUB#` กันไม่ให้ mailbox เดียวมีสอง login) |
| Folder | `USR#{userId}` | `FLD#{folderId}` | name, role (inbox/sent/drafts/junk/trash/archive), uidValidity, uidNext, counts |
| Message | `USR#{userId}` | `MSG#{folderId}#{uid:010d}` | blobKey, threadId, internalDate, size, flags, from, to, subject, snippet, hasAttachments, modseq |
| Thread index | `MID#{userId}#{sha1(Message-ID)}` | `#` | threadId (คำนวณจาก References/In-Reply-To) |
| Blob refcount | `BLOB#{s3Key}` | `#` | refs, size |
| Settings | `USR#{userId}` | `SET#{name}` | `SET#signature`: text, updatedAt (#18); ต่อไป vacation, forwarding, filters |
| App password | `USR#{userId}` | `APP#{id}` | name, argon2Hash, lastUsedAt |
| Contact | `USR#{userId}` | `CON#{id}` | name, emails (autocomplete) |
| Idempotency | `ING#{sesMessageId}` | `#` | TTL 7 วัน |
| Send key | `SNDK#{userId}` | `{idempotencyKey}` | id (outbound), messageId, state (pending / done), fingerprint (sha256 ของเมล), claimedAt (token กัน holder เก่า), TTL 1 วัน (#18) |
| Sent through SES | `SNT#{outboundId}` | `#` | sesMessageId, userId, domain, recipients, sentAt (λ events เชื่อแค่นี่) |
| Domain event counts | `EVC#{domain}` | `{yyyy-mm-dd}` | sent, bounced, complained, TTL 32 วัน |
| Event seen | `EVT#{key}` | `#` | กันนับ event ซ้ำ, TTL 15 วัน |
| Rate limit | `RL#{scope}#{yyyymmdd}` | `#` | counter, TTL 2 วัน |
| Audit log | `AUD#{domain}` | `{ts}#{ulid}` | actorId, actorEmail, action, target, detail (เช่นปลายทางใหม่ของ alias), expiresAt (TTL 365 วัน, `ts` ความกว้างคงที่จึงเรียงตามเวลา, ไม่ทับ entry เดิม) |

**GSIs**
- `GSI1` (thread view): `GSI1PK = THR#{userId}#{threadId}`, `GSI1SK = internalDate`
- `GSI2` (delta sync): `GSI2PK = USR#{userId}`, `GSI2SK = MOD#{modseq:015d}` (sparse, รวม tombstone ของ message ที่ถูกลบซึ่งมี TTL 30 วัน)

**เทคนิคที่ใช้**
- **Directory index** (#15): admin API list โดเมน, mailbox และ alias ของโดเมนด้วย Query (ไม่ Scan) ทุก entry เขียนใน transaction เดียวกับ item หลัก (`CreateDomain`, `CreateUser`, `LinkPrincipal`, `PutAlias`) โดย `CreateDomain` ไม่เขียนทับโดเมนที่มีอยู่ (#47) และ `PutAlias` ไม่เขียนทับ `ADDR#` ที่เป็น mailbox ข้อมูลที่เขียนก่อนมี index ใช้ `mailctl directory reindex` เติมให้ (scan ครั้งเดียว สร้างเฉพาะ entry ที่ขาด รันซ้ำได้ และย้าย entry แบบเก่า `DOM#{d}/ALS#{local}` และ `DOM#{d}/USR#{local}` ไป `ALS#{d}` และ `MBX#{d}`) การเขียน address และ alias ต้องผ่าน ConditionCheck ว่าโดเมนมีอยู่และไม่ถูกระงับ local part ต้องผ่าน allow-list `[a-z0-9]` คั่นด้วย `.` `_` `+` `-` ตัวเดียว ยาวไม่เกิน 64
- **UID/modseq allocation**: อ่าน `#STATE` (modseq, usedBytes, quotaBytes) และ `FLD#` (lastUid) แบบ consistent read แล้วเขียนค่าใหม่ใน `TransactWriteItems` เดียวกับตัว message โดยมีเงื่อนไข `modseq = :old` และ `lastUid = :old` ชนกันเมื่อไรก็อ่านใหม่แล้วลองอีก (optimistic concurrency) UID และ modseq จึงเรียงตามลำดับ commit จริงและไม่มีช่องว่าง เมลที่ SQS ส่งซ้ำถูกกันด้วย `DLV#{sesMessageId}` (TTL 15 วัน ยาวกว่าที่ SQS เก็บได้ 14 วัน)
- **Delta sync**: GSI2 เป็น eventually consistent และ item อาจปรากฏไม่เรียงลำดับ webmail (`useChangeSync`) จึงถามย้อนหลัง 50 modseq จากจุดที่มี ทุก 30 วินาทีขณะหน้าเว็บแสดงอยู่ และเมื่อกลับมาที่หน้าต่าง การใช้การเปลี่ยนแปลงซ้ำไม่มีผลเสีย เพราะ UID ในโฟลเดอร์ไม่ถูกใช้ซ้ำ และ `applyChanges` ทับข้อมูลเฉพาะเมื่อ modseq ใหม่กว่า ตำแหน่ง sync เก็บต่อ QueryClient จึงอยู่รอดเมื่อหน้าเมล remount ถ้าไม่ได้ sync เกิน 25 วัน ตามหลังเกิน 5 หน้า (500 รายการ) หรือ server ตอบ 400 จะตั้งตำแหน่งใหม่แล้วโหลดรายการใหม่ทั้งหมด ข้อจำกัด: ถ้า item หนึ่งปรากฏใน GSI ช้ากว่ารอบถัดไปและมีการเปลี่ยนแปลงตามหลังเกิน 50 รายการ อาจพลาดได้ จนกว่าจะโหลดหน้าใหม่
- **Threading**: ใช้ `MID#{userId}#{sha256(Message-ID)}` หา thread ของ parent ล่าสุดที่รู้จัก ถ้า reply มาถึงก่อน parent จะแยกเป็น thread ใหม่ (ข้อจำกัดที่ยอมรับ)
- **Trash/Junk auto-purge 30 วัน** ใช้ DynamoDB TTL (ลบฟรี) → Streams → `λ janitor` ลด refcount → ref = 0 จึงลบ S3 object และคืน quota
- **Listing**: UID เพิ่มตามลำดับเวลาที่เข้า จึง Query SK แบบ descending ได้เรียงจากใหม่ไปเก่าทันที

### S3 layout (bucket เดียว `aws-serverless-mail-store-{account}-{region}`)

```
inbound/{sesMessageId}            ← SES เขียน (raw MIME, source of truth)
sent/{userId}/{ulid}.eml          ← เมลที่ส่งออก
parsed/{blobId}.json              ← headers, text, sanitized HTML, รายการไฟล์แนบ (MIME part path)
dsn/{reportId}                    ← delivery report (DSN) ที่ส่งเข้า Inbox ผู้ส่ง (#20)
drafts/{ulid}                     ← draft ที่กำลังเขียน (MIME มี Bcc) parsed อยู่ที่ parsed/draft-{ulid}.json (#18)
tmp/uploads/{userId}/{ulid}       ← ไฟล์แนบขาออก (lifecycle ลบหลัง 1 วัน; browser PUT ตรงผ่าน presigned URL, bucket มี CORS ให้เฉพาะ origin ของ webmail)
tmp/attachments/{sha256(blobKey)[:32 hex]}/{part}   ← ไฟล์แนบที่แตกจาก raw ตอนกดดาวน์โหลด (cache 1 วัน, #85)
```

- ไฟล์แนบ**ไม่ถูกแตกเก็บซ้ำ**ตอน ingest แตกเฉพาะตอนกดดาวน์โหลดแล้ว cache 1 วัน พื้นที่จึงไม่ซ้ำสอง
- Lifecycle: object > 128 KB และอายุ > 180 วัน → Glacier Instant Retrieval (ไฟล์เล็กกว่า 128 KB อยู่ Standard ต่อ เพราะ IA/GIR คิดขั้นต่ำ 128 KB)
- Versioning + ลบ noncurrent version หลัง 30 วัน (กู้เมลที่ลบผิดได้)
- Bucket policy อนุญาต `ses.amazonaws.com` PutObject เฉพาะเมื่อ `aws:SourceAccount` และ `aws:SourceArn` ตรง, บังคับ TLS, Block Public Access

---

## 9. API (REST, JSON)

ทุก endpoint อยู่หลัง `/api` (CloudFront → HTTP API → λ api)

| กลุ่ม | Endpoints |
|---|---|
| Session | `GET /me` |
| Folders | `GET/POST /folders`, `PATCH/DELETE /folders/{id}` |
| Messages | `GET /folders/{id}/messages?cursor=&limit=`, `GET /messages/{folder}/{uid}`, `GET /messages/{folder}/{uid}/raw` → ลิงก์ presigned อายุ 5 นาที (ดาวน์โหลด `.eml`, ไม่ใช่ redirect เพราะ fetch ที่มี bearer token ตาม redirect ไป S3 ไม่ได้), `PATCH /messages/{folder}/{uid}` (flags, move), `POST /messages/bulk`, `DELETE /messages/{folder}/{uid}` |
| Attachments | `GET /messages/{folder}/{uid}/parts/{part}` → `{url, expiresIn}` ลิงก์ presigned อายุ 5 นาที (#85) |
| Sync | `GET /api/changes?since={modseq}&cursor=&limit=` (#75) คืน `data.messages` (สภาพปัจจุบัน) และ `data.removed` (tombstone: folder, uid, modseq) เรียงตาม modseq พร้อม `meta.modseq` และ `meta.nextCursor` ถ้ายังอ่านไม่จบ ถ้าไม่ส่ง `since` จะคืนเฉพาะ modseq ปัจจุบันเป็นจุดเริ่ม cursor ผูกกับผู้ใช้ ใช้ของคนอื่นไม่ได้ |
| Search | `GET /folders/{folder}/search?q=&cursor=&limit=` (#23) |
| Bulk | `POST /api/messages/{folder}/bulk` (#75) บน mailbox function รับ `{uids (1–50), action: flags (seen, flagged) / move (to) / delete}` ทำทีละฉบับเหมือน route ของเมลฉบับเดียว คืน `done` (uid กับสภาพใหม่ของเมล ถ้ายังมีอยู่) และ `failed` (uid กับรหัส: `not_found`, `no_such_folder`, `busy`, `error`, `not_done` เมื่อเวลาของ Lambda ใกล้หมด) webmail ส่งทีละ 50 ต่อกันไป |
| Compose | `POST /uploads`, `POST /drafts`, `DELETE /drafts/{uid}`, `POST /send` |
| Settings | `GET/PUT /settings/{signature,vacation,forwarding,filters}`, `GET/POST/DELETE /app-passwords` |
| Admin | `GET/POST /admin/domains`, `GET /admin/domains/{d}/dns`, `POST /admin/domains/{d}/verify`, `CRUD /admin/domains/{d}/users`, `CRUD /admin/domains/{d}/aliases`, `GET /admin/domains/{d}/stats` |

- **รูปแบบ response**: สำเร็จ `{"data": …, "meta": {…}}` ผิดพลาด `{"error": {"code", "message"}}` (`unauthorized` 401, `forbidden` 403, `bad_request` 400, `not_found` 404, `unavailable` 503 โดยไม่บอกสาเหตุ สาเหตุอยู่ใน log) ทุก response มี `Cache-Control: no-store`
- **Principal**: เชื่อเฉพาะ `sub` ของ access token (`token_use=access`, `client_id` และ `iss` ต้องตรงกับ web client และ user pool ตรวจซ้ำกับ authorizer) แล้วอ่าน principal จาก `SUB#` ด้วยกฎเดียวกับ sign-in guard (`auth.Authorize`) cache ที่ผ่านไว้ 60 วินาทีต่อ instance และ cache การปฏิเสธ 10 วินาที (กันการยิงซ้ำ) ไม่ cache error ของตาราง
- **Admin (อ่าน, #15)**: `GET /admin/domains` (super admin เห็นทุกโดเมน, domain admin เห็นแค่โดเมนตัวเอง), `GET /admin/domains/{d}` (สถานะ + ตาราง DNS + ไฟล์ BIND หรือ `meta.dnsPending` ถ้ายังไม่มี DKIM token), `GET /admin/domains/{d}/users?cursor=&limit=` (cursor คือ local part), `GET /admin/domains/{d}/aliases` ผู้ใช้ทั่วไปได้ 403 ก่อนอ่านอะไรเลย ส่วน domain admin ที่ถามโดเมนอื่นได้ 404 แบบเดียวกับโดเมนที่ไม่มีอยู่ จึงไม่รู้ว่าระบบ host โดเมนอะไรบ้าง admin ที่ถูกลด role ยังอ่านได้อีกไม่เกิน 60 วินาที (cache ของ principal) ซึ่งยอมรับได้สำหรับการอ่าน ส่วน request ที่ไม่ใช่ GET/HEAD อ่าน principal ใหม่แบบ consistent ทุกครั้ง (`AuthorizeFresh`) การลด role จึงหยุดการเขียนทันที
- **Admin (เขียน, #15)**: `PUT /admin/domains/{d}/aliases/{local}` (`{"targets": [...]}`) และ `DELETE …/aliases/{local}` (204) domain admin ตั้งปลายทางได้เฉพาะโดเมนตัวเอง super admin ได้ทุกที่ alias ทับ mailbox ไม่ได้ (409) `GET /admin/domains/{d}/audit?cursor=&limit=` คืน audit log ใหม่ไปเก่า body ต้องเป็น `application/json` (415) และเป็น JSON object เดียว ไม่เกิน 16 KB (413) ไม่มี field แปลกปลอม (400) โดเมนที่ถูกระงับแก้ไม่ได้ (404) ทุกการเขียนบันทึก `AUD#{domain}` (actor userId + อีเมล ณ ตอนนั้น, action, target, detail เช่นปลายทางใหม่, TTL 365 วัน) **ใน transaction เดียวกับการเปลี่ยนแปลง** ไม่มีการเปลี่ยนแปลงที่ไม่มีบันทึก การแก้ผ่าน `mailctl` บันทึก actor เป็น `mailctl` domain admin เห็นชื่อ actor เฉพาะคนในโดเมนตัวเอง การแก้โดย super admin โดเมนอื่นหรือ `mailctl` แสดงเป็น `byPlatform: true` โดยไม่บอกตัวตน domain admin เห็นปลายทางของ alias ทุกตัวแม้อยู่โดเมนอื่น เพราะเป็นผู้รับผิดชอบว่าเมลของโดเมนตัวเองไปที่ไหน
- **Admin (ผู้ใช้, #15)**, เสิร์ฟโดย `λ admin-users`: `POST /admin/domains/{d}/users` (`{"local", "role"?, "quotaBytes"?}`, 201) สร้าง mailbox แล้วสร้าง Cognito user (Cognito ส่งอีเมลเชิญ) แล้วผูก `SUB#` ถ้าขั้น Cognito ล้ม mailbox ยังอยู่และได้ 502 `invite_failed` ให้เรียก `POST …/users/{local}/invite` (`{"role"?}`) ซ้ำ `PATCH …/users/{local}` (`{"role"?, "status"?, "quotaBytes"?}`) เปลี่ยน role, status หรือ quota ใน transaction เดียวกับ audit โดยมีเงื่อนไขว่า role ยังเป็นค่าที่ admin เห็นตอนอ่าน (เปลี่ยนไปแล้วได้ 409) การระงับเรียก `AdminUserGlobalSignOut` ด้วย ถ้าล้มได้ 502 `signout_failed` ให้ส่งซ้ำ กติกา: API ให้ได้แค่ `USER` และ `DOMAIN_ADMIN` (`SUPER_ADMIN` ใช้ `mailctl` เท่านั้น) super admin เท่านั้นตั้ง quota ได้ (0 = ไม่จำกัด) mailbox ที่ domain admin สร้างได้ quota 5 GiB domain admin ระงับหรือลด role domain admin คนอื่นในโดเมนได้ mailbox ของ super admin แก้ได้แค่ quota และโดย super admin เท่านั้น ไม่มีใครแก้ role/status ของตัวเอง role/status ต้องมี sign-in ก่อน (409 `no_sign_in`) audit: `user.create` (quota), `user.link` (role), `user.update` (สิ่งที่เปลี่ยน) ทุกการเขียนของ admin (รวม alias) มี ConditionCheck บน `SUB#` ของผู้สั่งใน transaction เดียวกัน ว่ายัง ACTIVE และเป็น super admin หรือ admin ของโดเมนนี้ (ไม่ผ่านได้ 403) จึงไม่มีช่องว่างระหว่างตรวจสิทธิ์กับเขียน และ admin สองคนลด role กันพร้อมกันได้สำเร็จแค่คนเดียว ถ้า Cognito user ถูกลบไปแล้ว การ sign-out นับว่าสำเร็จ ถ้า sign-in ไปผูกกับ mailbox อื่นอยู่ได้ 409 (operator แก้ด้วย `mailctl`)
- **เปลี่ยนเมล (#21)**, เสิร์ฟโดย `λ mailbox` (role ของตัวเอง: อ่านตาราง, `PutItem`/`UpdateItem`/`DeleteItem` เฉพาะ `USR#*` และ `UpdateItem` เฉพาะ `BLOB#*`; S3 แค่ `PutObject`/`DeleteObject` บน `drafts/*` และ `parsed/draft-*`):
  - `PATCH /messages/{folder}/{uid}` (`{seen?, flagged?}`) เปลี่ยน flag ของเมล
  - `POST /messages/{folder}/{uid}/move` (`{folder}`) ย้ายเมลไปโฟลเดอร์ที่มีอยู่แล้ว ซึ่งจะได้ UID ใหม่
  - `DELETE /messages/{folder}/{uid}` ย้ายเมลไป `trash` แต่ถ้าอยู่ใน `trash` แล้วจะลบถาวร (204)
  - `PUT /settings/signature` (`{text}`) บันทึก signature ของผู้ใช้ที่ `USR#{id}` / `SET#signature` (#18) เป็นข้อความธรรมดา ไม่เกิน 1000 ตัวอักษร 20 บรรทัด ห้าม control character (ยกเว้น tab และขึ้นบรรทัด) ห้าม format character (zero-width, bidi override) ห้าม line/paragraph separator และ U+FFFD (ที่ JSON แปลงจาก UTF-8 เสีย) และห้ามบรรทัดที่ขึ้นต้นด้วย `>` (จะกลายเป็น quote) ตัดช่องว่างท้ายบรรทัดกับบรรทัดว่างท้ายข้อความทิ้ง ข้อความว่างคือลบ ส่วน `GET /settings/signature` (`{text, updatedAt?}`) เสิร์ฟโดย `λ api` ผ่าน route GET เดิม หน้าเขียนเมลใส่ signature ใต้บรรทัด `-- ` เหนือข้อความที่ quote หรือ forward
  - `POST /drafts` (body แบบเดียวกับ `POST /send` บวก `replaces`, 201 `{uid, modseq}`) บันทึก draft ลงโฟลเดอร์ `drafts` (#18) เป็นเมลจริง: MIME ที่เก็บ Bcc ไว้ที่ `drafts/{ulid}`, parsed ที่ `parsed/draft-{ulid}.json` และเมลที่มี flag `\Draft` กับ `\Seen` นับ quota เหมือนเมลอื่น (เต็มได้ 507 `mailbox_full`) draft ยังไม่ต้องมีผู้รับ หัวเรื่อง หรือเนื้อหา แต่ตรวจที่เหลือเหมือนการส่ง และ From ต้องเป็นที่อยู่ที่ผู้ใช้ส่งในนามได้ (โดเมนที่ไม่ active ก็บันทึก draft ได้) `replaces` คือ UID ของ draft ก่อนหน้า draft ใหม่เข้าและตัวเก่าออกใน transaction เดียว (modseq ขยับ 2: tombstone ของตัวเก่า แล้วตัวใหม่) แทนที่ได้เฉพาะเมลที่มี `\Draft` (ไม่งั้น 404) แล้วลบ object ของตัวเก่าทิ้ง การแทนที่เขียน `DRP#{uid เก่า}` → uid ใหม่ (TTL 1 วัน) ใน transaction เดียวกัน save ที่ retry หรือมาจากอีกแท็บด้วย uid เก่าจึงตามไปแทนตัวล่าสุด ไม่เกิด draft ซ้ำ ถ้าบันทึกไม่สำเร็จแน่ๆ (quota, ไม่มี draft, ชนกันจนหมดรอบ) จะลบ object ที่เพิ่งเขียน แต่ถ้า error ไม่ชัด (timeout) จะเก็บไว้ เพราะ transaction อาจ commit ไปแล้ว draft ไม่เข้า thread index (ไม่เก็บ Message-ID) และ Bcc อ่านจาก draft เท่านั้น (`mailparse.ParseDraft`) เมลขาเข้าที่ติด Bcc มาไม่แสดง
  - `DELETE /messages/drafts/{uid}` ของ draft ลบถาวรพร้อม object ทันที (ไม่ผ่าน trash ซึ่งจะทิ้ง Bcc ไว้ใน S3) เมลอื่นในโฟลเดอร์ drafts ยังย้ายไป trash ตามปกติ
  - `DELETE /drafts/{uid}` (204) ลบ draft ถาวรพร้อม object หลังส่งหรือเมื่อผู้ใช้ทิ้ง เฉพาะเมลที่มี `\Draft`
  - หน้าเขียนเมลบันทึก draft อัตโนมัติ 2 วินาทีหลังแก้ครั้งสุดท้าย และตอนปิด (ที่อยู่ที่พิมพ์ไม่ครบจะรอก่อน) ส่งแล้วลบ draft ปุ่ม Discard ถามก่อนแล้วลบ draft เปิด draft จากโฟลเดอร์ Drafts ด้วยปุ่ม Edit draft (คง From, Bcc, การจัดรูปแบบ และ thread)
  - **ทำในครั้งเดียว:** ทุกการเปลี่ยนเพิ่ม modseq ของผู้ใช้และของเมล ปรับตัวนับของโฟลเดอร์ (`total`, `unseen`, `sizeBytes`) และเขียน tombstone `TMB#{modseq}` (GSI2, TTL 30 วัน) สำหรับ delta sync ทั้งหมดใน `TransactWriteItems` เดียว โดยมีเงื่อนไขว่า modseq ยังเป็นค่าที่อ่านมา ถ้าแพ้ race จะอ่านใหม่แล้วลองอีกครั้ง
  - **flags:** ถ้าเอา flag สุดท้ายออก จะลบ attribute `flags` ทิ้งไปเลย (string set ว่างไม่ได้)
  - **ลบถาวร:** ลด `usedBytes` และ `refs` ของ `BLOB#` แต่ไม่ลบ object ใน S3 เพราะผู้รับหลายคนใช้ object เดียวกัน การลบ object เป็นงานของ janitor
  - **ความปลอดภัย:** key ทุกตัวสร้างจาก userId ของผู้เรียก เมลของคนอื่นจึงเป็น 404
  - **delta sync:** ผู้อ่าน GSI2 (`/api/changes`, #75) จะเห็นทั้งเมลที่เปลี่ยนและ tombstone `TMB#` ปนกัน เมลที่ถูกย้ายจึงปรากฏเป็นสองรายการ คือ tombstone ของ (โฟลเดอร์เดิม, UID เดิม) และ item ใหม่ที่มี UID ใหม่ client ที่ offline นานเกิน 30 วัน (อายุของ tombstone) ต้อง sync ใหม่ทั้งหมด
- **ดาวน์โหลดไฟล์แนบ (#85)**, เสิร์ฟโดย `λ api` (webmail, 512 MB, timeout 20 วินาที): `GET /messages/{folder}/{uid}/parts/{part}` ให้เฉพาะ part ที่ parsed ของเมลนั้นระบุว่าเป็นไฟล์แนบ (ไม่งั้น 404) ของเมลในกล่องของผู้ใช้เอง ครั้งแรกแตก part จาก raw ด้วย `mailparse.ExtractParts` (กฎเดียวกับ `Parse` เลข part จึงตรงกัน) เก็บสำเนาที่ `tmp/attachments/` ครั้งต่อไปใช้สำเนา ลิงก์บังคับ `Content-Disposition: attachment` (ชื่อไฟล์ UTF-8 ตาม RFC 6266 และชื่อ ASCII สำรอง) (ชื่อเข้ารหัสตาม RFC 5987 ทุก byte ที่ไม่ใช่ attr-char) และ Content-Type ตามจริงเฉพาะ PDF, PNG/JPEG/GIF/WebP, text/plain และ CSV ที่เหลือเป็น `application/octet-stream` part ที่ใหญ่เกิน (40 MB) หรือซับซ้อนเกินตอบ 422 `cannot_extract` (retry ไม่ช่วย ให้ดาวน์โหลด .eml แทน) เมลที่ raw หายไปตอบ 404 browser จึงไม่เปิด HTML หรือ SVG ที่แนบมาบนโดเมนของ bucket
- **ส่งเมล (#19)**, เสิร์ฟโดย `λ submit`: `POST /send` (`{from: {name, address}, to, cc, bcc: [{name, address}], subject, text, html, inReplyTo, references}`, ไม่เกิน 3 MiB) ตอบ 202 `{id, messageId}` เมื่อเข้าคิวแล้ว แล้ว sender จะส่งและเก็บสำเนาใน Sent ภายในไม่กี่วินาที error: 400 (ระบุ field ที่ผิด ไม่ระบุที่อยู่), 403 ส่งในนามที่อยู่นี้ไม่ได้, 409 `domain_inactive`, 409 `in_progress`, 410 `attachment_gone`, 429 `send_limit`
  - **ไฟล์แนบ (#18):** `POST /uploads {filename, contentType, size}` (λ submit) ตรวจชื่อ (บรรทัดเดียว ไม่มี path, นามสกุลที่ SES ไม่บล็อก) ชนิด (`type/subtype` ตัวเล็ก) และขนาด (1 byte ถึง 25 MB) แล้วตอบ 201 `{id, url, headers, expiresAt}`: presigned PUT ไป `tmp/uploads/{userId}/{ulid}` อายุ 15 นาที ลายเซ็นครอบ Content-Length และ Content-Type browser PUT ไฟล์ตรงไป S3 (CSP `connect-src` อนุญาต host ของ mail bucket) แล้ว `POST /send` ส่ง `attachments: [{uploadId, filename, contentType}]` และ/หรือ `forward: {folder, uid, parts}` (ไฟล์แนบของเมลที่ forward ตาม part path ของ parsed) λ submit อ่าน upload จาก prefix ของผู้ใช้เอง และดึง part จาก raw ของเมลเดิม (`inbound/`, `outbound/`, `dsn/`) ตรวจซ้ำ รวมกันไม่เกิน 20 ไฟล์และ 25 MB (base64 แล้วเมลทั้งฉบับยังต่ำกว่า 40 MB) แล้วสร้าง multipart/mixed อ่านแบบนับงบรวม (หยุดทันทีเมื่อเกิน 25 MB ไม่โหลดทั้งหมดเข้าหน่วยความจำ) upload ID ซ้ำในฉบับเดียวถูกปฏิเสธ ชนิด `multipart/*` และ `message/*` ถูกปฏิเสธตอน upload และไฟล์ที่ forward ชนิดนี้ (เมลที่แนบมา) ส่งต่อเป็น `application/octet-stream` ไฟล์ทุกตัวเข้ารหัส base64 ไฟล์ text ที่ forward ถูกแปลงเป็น UTF-8 ตอนอ่าน จึงประกาศ `charset=utf-8` `Parse` กับ `ExtractParts` ใช้กฎเดียวกันตัดสินว่า part ไหนคือเนื้อความ เลข part ที่ UI เห็นจึงตรงกับที่ดึงได้ ไฟล์ที่หายไป (upload หมดอายุ หรือเมลเดิมถูกลบ; S3 ตอบ AccessDenied แทน NoSuchKey เพราะ role ไม่มี ListBucket จึงนับเป็นหายเช่นกัน) ตอบ 410 `attachment_gone` lifecycle ลบ `tmp/` รวม version เก่าหลัง 1 วัน fingerprint ของ idempotency key นับ upload ID และ part ไม่ใช่ตัวไฟล์ λ submit ใช้ 1024 MB และ timeout 25 วินาที
  - **ไฟล์แนบในฉบับร่าง (#86):**
    - `POST /drafts` รับ `attachments` และ `forward` แบบเดียวกับ `/send` และ `outbound.LoadFiles` (ใช้ร่วมกับ submit) โหลดไฟล์ด้วยงบ 25 MB เดียวกัน
    - `BuildDraft` เก็บไฟล์ไว้ในเมลฉบับร่างพร้อม Bcc
    - คำตอบมี `attachments` เป็นรายการ part ของฉบับร่างใหม่ การบันทึกครั้งถัดไปและการส่งอ้างถึงไฟล์เหล่านี้ด้วย `forward: {folder: "drafts", uid, parts}` ไฟล์จึงไม่ต้องอัปโหลดซ้ำ
    - quota นับขนาดเต็มของฉบับร่าง
    - λ mailbox อ่าน `tmp/uploads/`, `inbound/`, `outbound/` และ `drafts/` ได้ ใช้ 1024 MB และ timeout 25 วินาที ส่วน λ submit อ่าน `drafts/` เพิ่ม
    - ข้อจำกัด: การบันทึกอัตโนมัติสร้างเมลฉบับร่างใหม่ทั้งฉบับทุกครั้ง รวมไฟล์ด้วย
  - header `Idempotency-Key` (16–64 ตัว `[A-Za-z0-9_-]`, ไม่บังคับ; webmail สร้าง UUID หนึ่งค่าต่อฉบับ) ทำให้ส่งซ้ำได้อย่างปลอดภัย (#18): ตรวจสิทธิ์ From ก่อนจอง key แล้ว key แรกจอง `SNDK#` ด้วย outbound ID ใหม่และ fingerprint ของเมล key ที่เข้าคิวแล้วตอบ receipt เดิมโดยไม่ส่งอีก key ที่กำลังส่งอยู่ตอบ 409 `in_progress` (`Retry-After: 5`) key ที่ใช้กับเมลเนื้อหาอื่นตอบ 422 `key_reused` ถ้าการส่งล้มเหลว key จะถูกปล่อย และ retry ของเมลเดิมจะเข้าคิวด้วย ID เดิม ส่วน claim ที่ค้างเกิน 1 นาที (λ ตาย) retry รับช่วงต่อด้วย ID เดิม เฉพาะ holder ที่ถือ token ปัจจุบันจึง finish หรือ release ได้ sender ส่งแต่ละ ID ครั้งเดียว (`SNT#`) จึงไม่ส่งซ้ำ แต่โควตาอาจถูกนับซ้ำในกรณีนี้ ฝั่ง web สร้าง key ใหม่เมื่อเนื้อหาเมลเปลี่ยนจากครั้งที่ส่งไม่สำเร็จ
- **Admin (โดเมน, #15)**, เสิร์ฟโดย `λ admin-domains`: `POST /admin/domains` (`{"name"}`, super admin, 201 พร้อมตาราง DNS; 409 ถ้ามีอยู่แล้ว; 502 `identity_failed` ถ้า SES ล้มเหลว และไม่มีอะไรถูกบันทึก), `POST /admin/domains/{d}/identity` (super admin, ตั้ง SES ซ้ำ ไม่ทำซ้ำสิ่งที่เสร็จแล้ว) และ `PATCH /admin/domains/{d}` (`{"status"?, "catchAll"?}`) กติกา: เปลี่ยนสถานะได้แค่ super admin เป็น `ACTIVE` หรือ `SUSPENDED` ระงับได้เฉพาะโดเมน `ACTIVE` ปลดระงับกลับเป็น `ACTIVE` สถานะอื่นเป็น `ACTIVE` ได้เมื่อ SES verify แล้ว (ไม่งั้น 409 `not_verified`) domain admin ตั้ง catch-all ของโดเมนตัวเองได้ (ต้องเป็น mailbox หรือ alias ที่มีอยู่ในโดเมน, `""` = ลบ) แต่แก้โดเมนที่ถูกระงับไม่ได้ audit: `domain.create`, `domain.dns`, `domain.update` ทุกการเขียนตรวจผู้สั่งใน transaction (สร้างโดเมนและเปลี่ยนสถานะต้องเป็น super admin)
- **IDOR**: request ระบุได้แค่ folder กับ UID ส่วน key ของ DynamoDB สร้างจาก `userId` ของ principal เสมอ mailbox ของคนอื่นจึงอ้างถึงไม่ได้ (ได้ 404)
- **Pagination**: `cursor` คือ UID ของรายการสุดท้ายในหน้าก่อน (`meta.nextCursor`) `limit` ปริยาย 50 สูงสุด 100
- เนื้อหาเมล (`parsed/{id}.json`) ส่งกลับใน response ถ้าไม่เกิน 4 MB ถ้าเกินจะได้ `meta.bodyTooLarge` ถ้าไม่มีไฟล์จะได้ `meta.bodyMissing` ทั้งสองกรณีให้ดาวน์โหลด raw แทน ฟิลด์ `html` มาจากผู้ส่ง ฝั่งเว็บต้องแสดงใน sandboxed iframe (#17)

**Realtime**: Phase 1 ใช้ delta sync ทุก 30 วินาที (request เล็กมากเพราะคืนเฉพาะสิ่งที่เปลี่ยน), Phase 2 เพิ่ม API Gateway WebSocket push

---

## 10. Webmail (frontend)

- React + TypeScript + Vite, TanStack Query (cache + delta sync), TanStack Virtual (รายการเมลหลักหมื่นไม่กระตุก)
- Layout 3-pane แบบ Roundcube, ปรับเป็น 1-pane บนมือถือ, dark mode, keyboard shortcuts, i18n ไทย/อังกฤษ
- UI ใช้ Fluent UI 2 (`@fluentui/react-components`) วาง layout แบบ cloud console: top bar สีเข้มบางๆ, folder nav ซ้ายที่ซ่อนได้, breadcrumb และ blade รายการเมลกับ blade อ่านเมลวางเคียงกัน ไม่ใช้ชื่อ โลโก้ หรือไอคอนผลิตภัณฑ์ของใคร
- Auth ใช้ Amplify v6 (SRP เท่านั้น) อ่านค่า pool จาก `/config.json` ตอนเปิดแอป ส่ง access token (ไม่ใช่ ID token) ไปที่ `/api/*` cache ของ React Query สร้างใหม่ทุก session และ API ตอบ 401 เมื่อไรจะกลับไปหน้า sign-in
  - token เก็บใน `localStorage` ตามค่าเริ่มต้นของ Amplify (เลือกแล้ว: เปิดแท็บใหม่ไม่ต้อง sign-in ซ้ำ) ความเสี่ยงคือ XSS ขโมย refresh token ได้ จึงคุมด้วย CSP `script-src 'self'`, access token อายุ 15 นาที, refresh token 7 วัน และเปิด token revocation ไว้ `signOut()` จึง revoke refresh token ที่ฝั่ง Cognito ด้วย
  - ลิงก์ดาวน์โหลด `/raw` ต้องเป็น `https://*.amazonaws.com` เท่านั้นก่อนเปลี่ยนหน้า
  - TOTP: ตั้งได้จากเมนู account → Security (side panel) และจากขั้น `CONTINUE_SIGN_IN_WITH_TOTP_SETUP` ตอน sign-in ใช้ `setUpTOTP` → `verifyTOTPSetup` → `updateMFAPreference({ totp: 'PREFERRED' })` QR code วาดในเบราว์เซอร์เป็น SVG data URL (secret ไม่ถูกส่งไปบริการภายนอก) ตั้งแต่ #49 pool บังคับ MFA ทุกคน ขั้นตั้งค่าตอน sign-in จึงเป็นทางหลัก
- **Admin (#22)**: ผู้ที่เป็น `SUPER_ADMIN` หรือ `DOMAIN_ADMIN` เห็นลิงก์ Mail / Admin ใน top bar ส่วน `/admin` แสดงรายการโดเมน และ `/admin/domains/{d}[/dns|/users|/aliases|/audit]` แสดงแท็บ Overview (สถานะ, catch-all), DNS records (ตาราง, copy ทีละค่า, copy หรือดาวน์โหลดไฟล์ BIND `{d}.zone` ที่สร้างในเบราว์เซอร์), Mailboxes (สร้างพร้อมเชิญ, เชิญซ้ำเมื่อยังไม่มี sign-in, แก้ role/status/quota โดยส่งเฉพาะค่าที่เปลี่ยน), Aliases (เพิ่ม แก้ปลายทางทีละบรรทัด ลบหลังยืนยัน) และ Audit log (ทีละ 50 รายการ) ปุ่มแก้ mailbox ตามกติกาของ API: role/status แก้ได้เมื่อมี sign-in แล้ว ไม่ใช่ของ super admin และไม่ใช่ตัวเอง quota แก้ได้แค่ super admin โดเมนที่ถูกระงับแก้ mailbox และ alias ไม่ได้ทุก role (store ปฏิเสธ) คำตอบ 5xx ที่คาดไว้แล้ว (`invite_failed`, `signout_failed`, `identity_failed`, `ses_unavailable`) แสดงข้อความบอกขั้นต่อไปแทนข้อความทั่วไป ปุ่มแสดงตาม role เท่านั้น เช่น เพิ่มโดเมน เปลี่ยนสถานะ และตั้ง SES identity ใหม่ เห็นแค่ super admin ส่วน domain admin แก้โดเมนที่ถูกระงับไม่ได้ **API เป็นผู้ตรวจสิทธิ์จริงทุกครั้ง** UI แค่ไม่แสดงปุ่มที่ใช้ไม่ได้ ผู้ใช้ทั่วไปที่เปิดลิงก์ `/admin` จะได้หน้าเมลแทน ข้อความ error 4xx จาก API แสดงตามที่ API เขียน และ 401 จากการเขียน (mutation) ก็พากลับไปหน้า sign-in เหมือนการอ่าน
- **เขียนเมล (#18 ส่วนแรก):**
  - ปุ่ม New message และ Reply / Reply all / Forward ในหน้าอ่านเมล เปิด panel ด้านขวา (`OverlayDrawer`) ส่งเป็น plain text จากที่อยู่ของผู้ใช้เองผ่าน `POST /api/send`
  - โหมดมืด (#23): เมนูบัญชี → Appearance เลือก Match system / Light / Dark เก็บใน localStorage (`aws-serverless-mail.colorScheme`) ค่าเริ่มต้นตามระบบและเปลี่ยนตามทันที (`prefers-color-scheme`) เนื้อเมลยังแสดงบนพื้นขาว (`color-scheme: light` ใน iframe) เพื่อให้สีที่ผู้ส่งออกแบบไว้อ่านได้ ส่วนอื่นใช้ token ของ Fluent ทั้งหมด
  - ภาษาไทย/อังกฤษ (#23): พจนานุกรมแบบมี type ใน `web/src/i18n/messages.ts` (`th` ต้องมีครบทุกคีย์ของ `en` ไม่งั้น build ไม่ผ่าน) ไม่ใช้ library เพิ่ม เลือกที่เมนูบัญชี → Language เก็บใน localStorage (`aws-serverless-mail.language`) ค่าเริ่มต้นตามภาษาของเบราว์เซอร์ ตั้ง `<html lang>` ตาม วันที่ใช้ locale ของภาษา (ไทยเป็น `th-TH` ปี พ.ศ.) ชื่อโฟลเดอร์ระบบแปลตาม role โฟลเดอร์ที่ผู้ใช้สร้างคงชื่อเดิม ข้อความ error จาก API ยังเป็นอังกฤษ ทำแล้ว: shell, หน้าเมล, อ่านเมล, ค้นหา, สถานะการส่ง, คีย์ลัด, ลายเซ็น, ความปลอดภัย, เขียนเมล (รวมข้อความ error และสถานะการอัปโหลด), หน้าเข้าสู่ระบบ บรรทัดอ้างอิงตอนตอบกลับ ("เมื่อ … เขียนว่า:") และหัวของการส่งต่อเขียนลงในเมลตามภาษาของผู้เขียน (เหมือน Gmail) ส่วน "Re:"/"Fwd:" ในหัวเรื่องคงเป็นมาตรฐานเดิม ยังเหลือ: admin
  - คีย์ลัดในหน้าเมล (#23): `/` ค้นหาในโฟลเดอร์, `c` เขียนเมลใหม่, `g` แล้ว `i`/`s`/`d` ไป Inbox/Sent/Drafts, `?` แสดงรายการ ไม่ทำงานขณะพิมพ์ในช่อง ใน editor ในเมนูหรือรายการที่รับปุ่มเอง เมื่อมี dialog, drawer หรือเมนูเปิด เมื่อกดค้าง หรือกด Ctrl/Alt/Cmd/Shift (ยกเว้น `?`) ปิดคีย์ลัดได้จากเมนูบัญชี → Keyboard shortcuts (WCAG 2.1.4, เก็บใน localStorage `aws-serverless-mail.shortcuts`)
  - Reply ตอบไปที่ Reply-To ถ้ามี (ไม่งั้น From) อ้างข้อความเดิมด้วย `> ` และใส่ `In-Reply-To` และ `References` (ไม่เกิน 50) จึงต่อ thread ได้
  - Reply all ตัดตัวเองออกและไม่ใส่ที่อยู่ซ้ำ ไม่ใส่ `Re:` ซ้อน Forward แนบ header เดิมไว้ในเนื้อความ (ยังไม่ส่งต่อไฟล์แนบ)
  - ช่องผู้รับรับได้ทั้ง `,` `;` และขึ้นบรรทัด รวมถึงรูปแบบ `Name <address>` ตรวจที่อยู่และจำนวนผู้รับ (ไม่เกิน 50) ก่อนเรียก API และข้อความ error จาก API (เช่น 429 `send_limit`) แสดงใน panel โดยไม่ทิ้งสิ่งที่เขียน
  - ปิดหรือ Discard ตอนที่มีการแก้ไขจะถามก่อนทิ้ง ส่งสำเร็จแสดง toast และ refresh โฟลเดอร์ Sent ทันทีและอีกครั้งหลัง 3 วินาที (sender เก็บสำเนาแบบ async)
- **จัดการเมล (#21):**
  - เปิดเมลที่ยังไม่อ่านแล้วระบบทำเครื่องหมายว่าอ่านแล้วเอง (ครั้งเดียวต่อเมล)
  - ในหน้าอ่านเมลมีปุ่ม Mark read/unread, Flag/Unflag, Move to (เมนูโฟลเดอร์อื่น) และ Delete ซึ่งย้ายไป Trash ส่วนใน Trash เป็น Delete forever ที่ถามก่อน
  - ผลลัพธ์อัปเดต cache ของรายการและหน้าอ่านทันที แล้ว refresh จำนวนในแต่ละโฟลเดอร์ เมลที่ย้ายหรือลบจะออกจากรายการและหน้าอ่านปิดลง
  - รายการเมลแสดงไอคอนธงสำหรับเมลที่ flag ไว้
- Editor (ส่วนที่สอง): TipTap (rich text) + plain text, signatures, identities (ส่งในนาม alias), ไฟล์แนบ, drafts
- **ความปลอดภัยของการแสดง HTML email** (ความเสี่ยงอันดับ 1 ของ webmail):
  - sanitize ฝั่ง server ตอน ingest (bluemonday) และ sanitize ซ้ำฝั่ง client (DOMPurify)
  - srcdoc ใส่ meta CSP ของตัวเองก่อนเนื้อเมลเสมอ (`default-src 'none'; img-src data: cid:` และเพิ่ม `https:` เมื่อกดแสดงรูป) DOMPurify ตัด `meta`, `base`, `link` และฟอร์มออก ลิงก์ทุกอันเปิดแท็บใหม่ด้วย `noopener noreferrer`
  - iframe ใช้ `sandbox="allow-popups allow-popups-to-escape-sandbox"` (ไม่มี `allow-scripts` และ `allow-same-origin`)
  - แสดงใน `<iframe sandbox srcdoc>` ที่ไม่มี `allow-scripts` + CSP เข้มงวด
  - บล็อกรูปภาพภายนอกเป็นค่าเริ่มต้น (กัน tracking pixel) มีปุ่ม "แสดงรูป"
  - ไฟล์แนบดาวน์โหลดด้วย `Content-Disposition: attachment` จาก presigned URL
- Admin panel อยู่ใน SPA เดียวกัน แสดงเมนูตาม role

---

## 11. Protocol gateway (Phase 2)

ให้แอปเมลทั่วไปใช้งานได้ โดยอ่าน/เขียนข้อมูลชุดเดียวกับ webmail

- **Go**: `emersion/go-imap` v2 (server), `emersion/go-smtp`, `emersion/go-message` (ตรวจความพร้อมของ go-imap v2 ก่อนเริ่ม เพราะเวอร์ชัน v2 อยู่ในสถานะ beta มานาน)
- รองรับ IMAP4rev1 + IDLE + MOVE + UIDPLUS (CONDSTORE ภายหลัง), SMTP submission 465 (implicit TLS) / 587 (STARTTLS)
- **Stateless**: ข้อมูลทั้งหมดอยู่ใน DynamoDB/S3 จึงรันบน **Spot** ได้ ASG min = max = 1 (t4g.nano/micro/small แบบ capacity-optimized) ตอน boot user-data ผูก Elastic IP ให้ instance ใหม่ ถ้า Spot ถูกเรียกคืน client จะ reconnect เองภายในไม่กี่วินาที
- **TLS**: Let's Encrypt ผ่าน certmagic + DNS-01 challenge กับ Cloudflare (ACM export cert ให้ EC2 ฟรีไม่ได้) ขอเป็น wildcard เพื่อไม่ให้ชื่อ host อยู่ใน CT log ([ADR-013](decisions.md#adr-013))
- **IDLE notification**: ingest publish ไป SNS `mailbox-events` → SQS ของ gateway (long polling)
- **ไม่ต้องขอปลด port 25 และไม่ต้องตั้ง PTR** เพราะ gateway ไม่ได้ส่งเมลไปหา MTA อื่นโดยตรง การส่งออกทั้งหมดไปผ่าน SQS outbound → SES
- Security group เปิด 993/465/587 เท่านั้น, ไม่มี SSH (ใช้ SSM Session Manager), IMDSv2, rate limit การ login ต่อ IP/บัญชี
- อยู่ใน public subnet + VPC gateway endpoints ของ S3/DynamoDB (ฟรี) **ไม่มี NAT Gateway**
- Client autoconfig: ดาวน์โหลด `.mobileconfig` (iOS/macOS) จากหน้า settings + SRV records (RFC 6186)

---

## 12. New-mail notifications

แจ้งเตือนเมื่อมีเมลเข้า **โดยไม่อยู่บนเส้นทางรับเมล**: ingest เขียน message สำเร็จแล้วจึง publish event `MessageDelivered` ไปที่ SNS `mailbox-events` (topic เดียวกับที่ gateway ใช้ทำ IMAP IDLE) → SQS + DLQ → `λ notifier` → ช่องทางที่ผู้ใช้เปิดไว้ แจ้งเตือนช้าหรือพังก็ไม่กระทบการรับเมล

| ช่องทาง | เด้งเมื่อ | ค่าใช้จ่าย | Phase |
|---|---|---|---|
| **Web Push** (PWA + service worker, VAPID) | ปิดแท็บ/เบราว์เซอร์แล้วก็ยังเด้งบน desktop และ Android, บน iPhone/iPad (iOS 16.4+) เมื่อติดตั้งผ่าน "Add to Home Screen" | ฟรี (ส่งตรงไป push service ของเบราว์เซอร์) | 2 |
| In-app realtime (WebSocket) | เปิด webmail อยู่ | ≈ $0 | 2 |
| IMAP IDLE | แอปเมลบน desktop และ Android | รวมใน gateway | 2 |
| Webhook: Telegram / Slack / Discord / LINE Messaging API | ในแอปนั้น | ฟรี (LINE Official Account มีโควตาข้อความฟรีจำกัด, LINE Notify ปิดบริการแล้ว) | 3 |

- iOS Mail ไม่รองรับ push แบบทันทีกับ IMAP ทั่วไป (ดึงตามรอบ) ผู้ใช้ iPhone จึงควรใช้ Web Push ผ่าน PWA
- Settings ต่อผู้ใช้: เปิด/ปิดต่อช่องทาง, เฉพาะ Inbox (ไม่แจ้ง Junk), VIP only, quiet hours, ซ่อนหัวข้อ
- Subscription เก็บที่ `USR#{userId}` / `PUSH#{subscriptionId}` (endpoint, p256dh, auth) ลบอัตโนมัติเมื่อ push service ตอบ 404/410
- VAPID private key อยู่ใน SSM Parameter Store (SecureString)
- ใช้ Web Push `tag` รวมเมลหลายฉบับเป็นการแจ้งเตือนเดียว ไม่เด้งรัว

---

## 13. Search

| Phase | วิธี | ข้อดี / ข้อเสีย |
|---|---|---|
| 1 (ทำแล้ว, #23) | Query `USR#{id}` / `MSG#{folder}#` ใหม่สุดก่อน + `contains(searchText, :term)` ทุกคำ (AND) บน `searchText` (lowercase ไม่เกิน 2 KB: หัวเรื่อง ชื่อและที่อยู่ From/To/Cc และต้นเนื้อความ เขียนตอน deliver) อ่านรอบละ 200 ฉบับ ไม่เกิน 10 รอบต่อคำขอ หยุดเมื่อได้ครบ `limit` แล้วคืน `nextCursor` (UID) ให้ค้นต่อ หน้าหนึ่งอาจว่างทั้งที่ยังมีเมลเก่ากว่าให้ค้น เว็บจึงมีปุ่ม "Search older messages" คำค้น 2–100 ตัวอักษร ไม่เกิน 5 คำ | ไม่มีค่าคงที่, ค้นภาษาไทยแบบ substring ได้ เหมาะกับ mailbox ระดับหมื่นฉบับ |
| 3 | **ดัชนีต่อผู้ใช้ด้วย SQLite FTS5 (tokenizer `trigram`) เก็บบน S3** เขียนผ่าน SQS FIFO (`MessageGroupId = userId` จึงมี writer เดียวต่อผู้ใช้) λ search cache ไฟล์ไว้ใน `/tmp` | full-text ใน body, ค้นภาษาไทยได้ (trigram ไม่ต้องตัดคำ), ค่าใช้จ่ายแทบ 0 |

ไม่ใช้ OpenSearch Serverless เพราะมีค่าขั้นต่ำหลักร้อยดอลลาร์ต่อเดือน ([ADR-009](decisions.md#adr-009))

---

## 14. Security checklist

- [ ] IAM role แยกต่อ Lambda แบบ least privilege (CDK grant)
- [ ] ทุก handler ตรวจ `principal.domain` กับ resource + integration test สำหรับ IDOR ข้าม tenant
- [ ] S3: Block Public Access, SSE-S3, enforce TLS, SES PutObject มีเงื่อนไข SourceAccount/SourceArn
- [x] CloudFront OAC, HSTS, CSP, `X-Content-Type-Options`, `Referrer-Policy` (stack `MailWeb`)
- [ ] HTML sanitize 2 ชั้น + sandboxed iframe + บล็อกรูปภายนอก
- [ ] Outbound guardrails (สิทธิ์ From, quota, auto-suspend เมื่อ bounce/complaint สูง)
- [ ] MFA สำหรับ admin, app passwords สำหรับ IMAP/SMTP
- [x] GitHub Actions → AWS ผ่าน OIDC (ไม่มี access key), diff role อ่านอย่างเดียวสำหรับ PR
- [ ] Hostname ไม่บอกหน้าที่ + wildcard certificate + ไม่มี SRV/autoconfig ([ADR-013](decisions.md#adr-013))
- [ ] Audit log การกระทำของ admin + CloudTrail
- [ ] Secrets ใน SSM Parameter Store เท่านั้น, ไม่มีใน repo

---

## 15. Observability & cost guardrails

- Log แบบ JSON (structured) พร้อม `requestId`, `domain`, `userId` (ไม่ log เนื้อหาเมล), retention 14 วัน (`goFunction`)
- Metrics (EMF, #25): `internal/metrics` เขียน log event รูปแบบ Embedded Metric Format ลง CloudWatch Logs แล้ว CloudWatch แปลงเป็น metric เอง (ไม่ต้องเรียก API ไม่ต้องมีสิทธิ์เพิ่ม) namespace `aws-serverless-mail` มิติเดียวคือ `Service`
  - `Ingest`: `MessagesStored`, `MailboxDeliveries`, `MailboxesFull`, `MessagesUnrouted`, `MessagesDropped`, `Bounces`
  - `Submit`: `MessagesQueued`, `Recipients`, `AttachmentBytes`
  - `Sender`: `MessagesSent`, `LocalCopies`, `Undeliverable`, `SESRejected`
- Dashboard `aws-serverless-mail` (stack `MailObservability`, อ้างชื่อ resource จาก `names.ts`; API ID อ่านจาก SSM `/mail/aws-serverless-mail/http-api-id` (SSM สงวนชื่อที่ขึ้นต้นด้วย aws) ที่ MailApi เขียน ไม่ใช้ stack export เพื่อให้ยังเปลี่ยน API ได้): mail flow จาก EMF, SES reputation, อายุข้อความเก่าสุดของทุกคิว, จำนวนใน DLQ, webmail API (count/4xx/5xx/p95), Lambda errors และ duration p95 ทุกฟังก์ชัน, concurrency และ throttle ของทั้ง account
- Alarms → SNS email:
  - DLQ > 0 ทุกคิว, คิวขาออกค้าง 15 นาที, API 5xx, sign-in guard
  - Lambda errors (crash/timeout ≥ 3 ใน 5 นาที) ทุกฟังก์ชันหลัก: api, admin-users, admin-domains, mailbox, submit, ingest, sender, events
  - Lambda throttle ใดก็ได้ใน account ≥ 1 (quota concurrency ใช้ร่วมกัน, #3)
  - SES bounce rate ≥ 4% / complaint rate ≥ 0.08% ของ configuration set (ต่ำกว่าจุดที่ SES เริ่ม review คือ 5% / 0.1%; ปริมาณเมลยังน้อย เกณฑ์ 2% / 0.05% จะดังเพราะ bounce ครั้งเดียว)
- Deliverability: ทดสอบด้วยมือตาม `docs/deployment.md` (mail-tester.com และ header ใน Gmail)
- AWS Budgets แจ้งที่ $10 และ $25 + Cost Anomaly Detection, tag ทุก resource `Project=aws-serverless-mail`

---

## 16. Repository layout

```
aws-serverless-mail/
├── infra/                 # AWS CDK (TypeScript) แยก stack: data, mail-edge, api, web, gateway, observability
├── backend/               # Go module เดียว ใช้ร่วมกันทั้ง Lambda และ gateway
│   ├── cmd/
│   │   ├── api/           # λ REST API (webmail + admin)
│   │   ├── ingest/        # λ inbound pipeline
│   │   ├── sender/        # λ outbound
│   │   ├── events/        # λ SES delivery events
│   │   ├── domains/       # λ ขั้นตอนใน Step Functions
│   │   ├── janitor/       # λ DynamoDB Streams cleanup
│   │   ├── notifier/      # λ new-mail notifications (Web Push, webhooks)
│   │   └── gateway/       # IMAP + SMTP submission (EC2)
│   └── internal/
│       ├── dnsrecords/    # DNS records ต่อโดเมน + BIND export (มีแล้ว)
│       ├── store/         # repository: DynamoDB + S3
│       ├── mailparse/     # parse, sanitize, snippet, charset (TIS-620) (มีแล้ว)
│       ├── routing/       # address resolution, aliases, filters, auto-reply
│       ├── auth/          # principal, roles, app passwords
│       └── dnscheck/      # DoH checker + Cloudflare client
├── web/                   # React + Vite (webmail + admin)
├── docs/                  # เอกสารนี้ + ADR + diagrams
└── .github/workflows/     # lint, test, cdk diff (PR), deploy (main)
```

---

## 17. Testing strategy

| ระดับ | เครื่องมือ | ครอบคลุม |
|---|---|---|
| Unit | Go `testing` (table-driven), Vitest | MIME parse/build, charset, routing, filters, sanitize, UID/modseq logic |
| Integration | DynamoDB Local + MinIO (หรือ LocalStack) ใน CI | repository, ingest end-to-end จาก fixture `.eml`, tenant isolation |
| E2E | Playwright | login, อ่าน, เขียน-ส่ง, ไฟล์แนบ, admin เพิ่มโดเมน/ผู้ใช้ |
| Mail flow smoke | สคริปต์ใน staging | ส่งจริงผ่าน SES ไปยังกล่องทดสอบและตรวจว่าเข้า inbox, คะแนนจาก mail-tester.com |
| IMAP compliance (Phase 2) | imaptest / Thunderbird / iOS | คำสั่งหลัก, IDLE, MOVE |

เป้า coverage ≥ 80% สำหรับ `backend/internal` และ fixture `.eml` จริงหลายแบบ (ไทย, multipart, inline image, calendar invite)

---

## 18. ข้อจำกัดที่รู้อยู่แล้ว

| ข้อจำกัด | ผลกระทบ | วิธีรับมือ |
|---|---|---|
| SES ปฏิเสธผู้รับที่ไม่มีอยู่ตอน SMTP ไม่ได้ | ผู้ส่งได้ 250 OK ก่อน | `SendBounce` เฉพาะเมื่อ SPF/DMARC ผ่าน |
| Forward ไปภายนอกต้อง rewrite From | ผู้รับเห็น "via" | ใส่ Reply-To ต้นฉบับ, แจ้งในหน้า settings |
| Active receipt rule set ได้ชุดเดียวต่อ region ต่อ account | ใช้ account ร่วมกับงานอื่นไม่สะดวก | แยก AWS account ของโปรเจกต์นี้ |
| ทุก tenant ใช้ SES reputation ร่วมกัน | tenant เดียวทำทั้งระบบเสีย | guardrails ข้อ 5 + auto-suspend |
| ขนาดเมลสูงสุด 40 MB (SES) | ไฟล์ใหญ่ส่งไม่ได้ | จำกัด 25 MB ใน UI, แนะนำแชร์ลิงก์ |
| ไม่มี IMAP ใน Phase 1 | ใช้ได้ผ่านเว็บเท่านั้น | Phase 2 gateway |
