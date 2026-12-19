# Architecture Decision Records

รูปแบบย่อ: **บริบท → การตัดสินใจ → ผลที่ตามมา → ทบทวนเมื่อ**

| ADR | เรื่อง | สถานะ |
|---|---|---|
| [001](#adr-001) | ใช้ SES เป็น MTA กับโลกภายนอก แทน Postfix บน EC2 | Accepted |
| [002](#adr-002) | ใช้ SES receipt rules แบบเดิม ไม่ใช้ Mail Manager | Accepted |
| [003](#adr-003) | Region `ap-southeast-1` | Accepted |
| [004](#adr-004) | DynamoDB single-table on-demand แทน RDS/Aurora | Accepted |
| [005](#adr-005) | Raw MIME บน S3 เป็น source of truth, แตกไฟล์แนบเมื่อมีคนขอ | Accepted |
| [006](#adr-006) | Lambda อยู่นอก VPC, ไม่มี NAT Gateway | Accepted |
| [007](#adr-007) | Cognito Lite สำหรับเว็บ + app passwords สำหรับ IMAP/SMTP | Accepted |
| [008](#adr-008) | การจัดการผู้รับที่ไม่มีอยู่จริง | Accepted |
| [009](#adr-009) | Search แบบไม่มีค่าคงที่ แทน OpenSearch | Accepted |
| [010](#adr-010) | Go backend ใช้ร่วม Lambda + gateway, React frontend, CDK TypeScript | Accepted |
| [011](#adr-011) | Webmail เขียนเองบน API ของเรา, IMAP เป็น Phase 2 | Accepted |
| [012](#adr-012) | แยก AWS account + SES à la carte | Amended (2026-12-13) |
| [013](#adr-013) | Hostname ที่ไม่บอกว่าเป็นระบบเมล + wildcard certificate | Accepted |
| [014](#adr-014) | คนเข้า AWS ผ่าน IAM Identity Center, permission sets เป็นโค้ด | Accepted |

---

<a id="adr-001"></a>
## ADR-001: ใช้ SES เป็น MTA กับโลกภายนอก แทน Postfix บน EC2

**บริบท**: EC2 ถูกบล็อก port 25 ขาออกตั้งแต่แรก ต้องยื่นขอปลด และ IP ใหม่ของ EC2 มักมี reputation ต่ำ ทำให้เมลตกสแปม การรัน Postfix + Rspamd + ClamAV ต้องใช้ instance ที่มี RAM 2–4 GB เปิดตลอด และต้อง patch/ดูแลเอง

**การตัดสินใจ**: ใช้ SES รับเมลเข้า (receipt rules) และส่งเมลออก (SESv2 API) โค้ดของเราไม่คุย SMTP port 25 กับใครเลย

**ผลที่ตามมา**: (+) ไม่มีค่าคงที่, deliverability ดีตั้งแต่วันแรก, ได้ spam/virus scan และ DKIM signing ฟรี (−) ปฏิเสธผู้รับตอน SMTP ไม่ได้ ([ADR-008](#adr-008)), forward ไปภายนอกต้อง rewrite From, ทุก tenant ใช้ reputation ของ SES account ร่วมกัน

**ทบทวนเมื่อ**: เมลเข้าเกิน ≈ 80,000 ฉบับ/เดือน ซึ่งเป็นจุดที่ inbound MTA ของตัวเองเริ่มถูกกว่า ([cost-estimate](cost-estimate.md))

---

<a id="adr-002"></a>
## ADR-002: ใช้ SES receipt rules แบบเดิม ไม่ใช้ Mail Manager

**บริบท**: SES Mail Manager มีความสามารถมากกว่า (recipient address lists, ปฏิเสธตอน SMTP, archiving, add-ons) แต่มีค่า ingress endpoint $50/เดือน (คิดแม้สถานะ Closed) และค่า processing $0.15/1,000 ฉบับ

**การตัดสินใจ**: ใช้ receipt rule set แบบเดิม: rule เดียว ไม่ระบุ recipient, `ScanEnabled`, action S3 + SNS

**ผลที่ตามมา**: ประหยัด $50+/เดือน แลกกับการตรวจผู้รับในโค้ดเอง

**ทบทวนเมื่อ**: ลูกค้าต้องการ SMTP-time rejection หรือ archiving ตามกฎหมายจริงจัง

---

<a id="adr-003"></a>
## ADR-003: Region `ap-southeast-1` (Singapore)

**บริบท**: ผู้ใช้อยู่ไทย region Thailand (`ap-southeast-7`) มี SES ส่งออกได้ แต่**ไม่รองรับ SES email receiving** ส่วน Singapore รองรับ (`inbound-smtp.ap-southeast-1.amazonaws.com`) และ latency จากไทยต่ำ

**การตัดสินใจ**: วางทุก resource ไว้ที่ Singapore (resource สำหรับ receiving ต้องอยู่ region เดียวกับ SES endpoint)

**ผลที่ตามมา**: latency API จากไทยต่ำ ราคาสูงกว่า us-east-1 เล็กน้อย ส่วน webmail ผ่าน CloudFront edge ในไทยอยู่แล้ว

**ทบทวนเมื่อ**: SES receiving เปิดใน `ap-southeast-7`

---

<a id="adr-004"></a>
## ADR-004: DynamoDB single-table on-demand แทน RDS/Aurora

**บริบท**: Access pattern ของ mailbox ชัดเจนและเป็น key-based เกือบทั้งหมด (ตามผู้ใช้ → folder → UID) RDS ตัวเล็กสุดมีค่าคงที่ ≈ $15+/เดือน, Aurora Serverless v2 scale-to-zero ได้แต่ resume ช้าหลายวินาที

**การตัดสินใจ**: DynamoDB ตารางเดียว on-demand + 2 GSI (thread, delta sync), PITR, TTL, Streams

**ผลที่ตามมา**: (+) ไม่มี idle cost, latency ระดับ ms, TTL ลบฟรี (−) ต้องออกแบบ key ล่วงหน้า, ค้นหาแบบ ad-hoc ยาก (แก้ใน [ADR-009](#adr-009))

---

<a id="adr-005"></a>
## ADR-005: Raw MIME บน S3 เป็น source of truth, แตกไฟล์แนบเมื่อมีคนขอ

**บริบท**: IMAP ต้องคืน byte ของเมลต้นฉบับได้ตรงทุกตัว การแตกไฟล์แนบเก็บแยกตอน ingest ทำให้พื้นที่ซ้ำสองเท่า

**การตัดสินใจ**: เก็บ raw `.eml` หนึ่งชุดต่อฉบับ (ใช้ร่วมกันทุกผู้รับผ่าน refcount) + `parsed.json` ขนาดเล็ก ไฟล์แนบแตกจาก raw ตอนกดดาวน์โหลดแล้ว cache ใน `tmp/` 1 วัน Lifecycle ย้าย object > 128 KB อายุ > 180 วันไป Glacier Instant Retrieval

**ผลที่ตามมา**: พื้นที่น้อยที่สุด และ metadata พังเมื่อไรก็ rebuild จาก S3 ได้ ดาวน์โหลดไฟล์แนบครั้งแรกช้ากว่าเล็กน้อย

---

<a id="adr-006"></a>
## ADR-006: Lambda อยู่นอก VPC, ไม่มี NAT Gateway

**บริบท**: NAT Gateway ใน Singapore ≈ $43/เดือนต่อ AZ บวกค่า data processing มากกว่าค่าระบบทั้งหมดใน Scenario A หลายเท่า Lambda ใช้แค่ AWS APIs ที่เข้าถึงผ่าน IAM อยู่แล้ว

**การตัดสินใจ**: Lambda ไม่ผูก VPC, gateway EC2 อยู่ public subnet (security group เปิดเฉพาะ 993/465/587) + VPC gateway endpoints ของ S3 และ DynamoDB (ฟรี)

**ผลที่ตามมา**: ไม่มีค่าเครือข่ายคงที่ ความปลอดภัยพึ่ง IAM + security group (ไม่มีฐานข้อมูลที่ต้องซ่อนใน private subnet)

---

<a id="adr-007"></a>
## ADR-007: Cognito Lite สำหรับเว็บ + app passwords สำหรับ IMAP/SMTP

**บริบท**: ต้องการ MFA บนเว็บ แต่ IMAP/SMTP ส่ง MFA ไม่ได้ การเขียนระบบ auth เองเสี่ยงด้านความปลอดภัย

**การตัดสินใจ**: Cognito User Pool tier Lite (ฟรี 10,000 MAU) username = อีเมลเต็ม, `custom:domain` แบบ immutable role/สถานะโหลดจาก DynamoDB ทุก request (cache 60 วินาที) IMAP/SMTP ใช้ app passwords (argon2id) ที่ผู้ใช้สร้าง/เพิกถอนได้เอง

**ผลที่ตามมา**: auth ระดับ production ไม่มีค่าใช้จ่าย, ระงับผู้ใช้มีผลทันที, ไม่ต้องใช้ access-token customization (ต้องใช้ tier Essentials)

---

<a id="adr-008"></a>
## ADR-008: การจัดการผู้รับที่ไม่มีอยู่จริง

**บริบท**: SES ตอบ 250 OK ทุกที่อยู่ในโดเมนที่ verify แล้ว ถ้าเรา bounce ทุกฉบับ จะส่ง bounce ไปหาผู้ส่งที่ถูกปลอม (backscatter) ซึ่งทำลาย reputation

**การตัดสินใจ**: ingest เรียก `SendBounce` (5.1.1) **เฉพาะเมื่อ SPF = PASS และ DMARC ≠ FAIL** นอกจากนั้นทิ้งเงียบๆ และนับ metric `UnknownRecipientDropped` โดเมนที่เปิด catch-all ส่งเข้า mailbox ที่กำหนด

**ผลที่ตามมา**: ผู้ส่งจริงยังได้รับแจ้งว่าที่อยู่ผิด และไม่เกิด backscatter

---

<a id="adr-009"></a>
## ADR-009: Search แบบไม่มีค่าคงที่ แทน OpenSearch

**บริบท**: OpenSearch Serverless มีค่า OCU ขั้นต่ำหลักร้อยดอลลาร์ต่อเดือน มากกว่าทั้งระบบ ภาษาไทยไม่มีช่องว่างระหว่างคำ tokenizer ทั่วไปจึงค้นไม่เจอ

**การตัดสินใจ**: Phase 1 ใช้ DynamoDB query + filter บนฟิลด์ lowercase (substring ทำงานกับภาษาไทย) Phase 3 ใช้ดัชนี SQLite FTS5 tokenizer `trigram` ต่อผู้ใช้ เก็บบน S3 อัปเดตผ่าน SQS FIFO (writer เดียวต่อผู้ใช้)

**ผลที่ตามมา**: ค้นหาได้ทั้งไทยและอังกฤษแบบแทบไม่มีค่าใช้จ่าย Phase 1 ช้าลงเมื่อ mailbox เกินหลายหมื่นฉบับ

**ทบทวนเมื่อ**: ผู้ใช้หลักพันคนหรือต้องการ relevance ranking ขั้นสูง

---

<a id="adr-010"></a>
## ADR-010: Go backend ใช้ร่วม Lambda + gateway, React frontend, CDK TypeScript

**บริบท**: logic ของ mailbox (routing, MIME, UID/modseq, store) ต้องใช้ทั้งใน Lambda และ IMAP gateway ถ้าเขียนสองภาษาจะ drift

**การตัดสินใจ**: backend เป็น Go module เดียว (`internal/` ใช้ร่วม, `cmd/` แยกตาม entrypoint) Lambda รัน `provided.al2023` บน arm64 frontend เป็น React + TypeScript ส่วน IaC ใช้ AWS CDK (TypeScript)

**ผลที่ตามมา**: cold start สั้น, memory 128–256 MB พอ, ไลบรารี IMAP/SMTP/MIME ของ Go ครบ ใน portfolio เห็นทั้ง Go, TypeScript และ IaC

---

<a id="adr-011"></a>
## ADR-011: Webmail เขียนเองบน API ของเรา, IMAP เป็น Phase 2

**บริบท**: Roundcube/SnappyMail ต้องมี IMAP server + PHP server เปิดตลอด และไม่ได้แสดงฝีมือของเรา

**การตัดสินใจ**: เขียน React webmail ที่ให้ความรู้สึกแบบ Roundcube บน REST API + delta sync ของเราเอง IMAP/SMTP gateway มาใน Phase 2 โดยใช้ข้อมูลชุดเดียวกัน

**ผลที่ตามมา**: Phase 1 ไม่มี server เลย แต่แอปเมลบนมือถือ/เดสก์ท็อปจะใช้ได้หลัง Phase 2

---

<a id="adr-012"></a>
## ADR-012: แยก AWS account + SES à la carte

**บริบท**: ใน region หนึ่ง account มี active receipt rule set ได้ชุดเดียว, SES reputation ผูกกับ account, และตั้งแต่ 21 ก.ค. 2026 บัญชีใหม่เริ่มที่ plan Essentials ซึ่งค่าส่งออกแพงกว่า à la carte

**การตัดสินใจ**: สร้าง AWS account ใหม่ใน AWS Organizations สำหรับโปรเจกต์นี้ แล้วเปลี่ยน SES เป็น à la carte

**ผลที่ตามมา**: แยกค่าใช้จ่ายและ blast radius ได้ชัดเจน ค่าส่งออก $0.10 แทน $0.16 ต่อ 1,000 ฉบับ (ก่อนเปลี่ยนควรตรวจราคา inbound ของแต่ละ plan ใน console)

**แก้ไข (2026-12-13)**: deployment จริงใช้ AWS account ที่มีอยู่แล้ว ซึ่ง SES ได้ production access แล้วและยังไม่มี active receipt rule set
- ทุก resource ขึ้นต้นด้วย `aws-serverless-mail` และติด tag `Project` เพื่อแยกค่าใช้จ่าย
- ก่อน stack เปิดใช้ receipt rule set ต้องตรวจว่าไม่มีชุดอื่น active อยู่ เพราะการ activate จะปิดชุดเดิมของ account
- คง SES plan Essentials ไว้: ที่ปริมาณ < 10,000 ฉบับ/เดือน ส่วนต่างไม่ถึง $0.60/เดือน, Essentials รวม Virtual Deliverability Manager แล้ว และ plan เป็นค่าระดับ account ที่กระทบ workload อื่น
- ทบทวนเมื่อส่งเกิน 100,000 ฉบับ/เดือน หรือเมื่อ workload อื่นต้องการ SES reputation แยก

---

<a id="adr-013"></a>
## ADR-013: Hostname ที่ไม่บอกว่าเป็นระบบเมล + wildcard certificate

**บริบท**: บอทสแกนหา `mail.`, `webmail.`, `imap.`, `smtp.` จาก wordlist ทุกวัน และทุกใบรับรอง TLS ถูกบันทึกใน Certificate Transparency (CT) log สาธารณะ ทำให้ hostname ใหม่ถูกพบภายในไม่กี่นาที

**การตัดสินใจ**
- ตั้งชื่อ host ของ webmail และ gateway เป็นคำที่ไม่บอกหน้าที่ (เช่น ศัพท์ distributed systems) และให้ตั้งค่าได้ ไม่ hardcode
- ใช้ wildcard certificate `*.<platform-domain>` ทั้ง ACM (CloudFront) และ Let's Encrypt (gateway, DNS-01) ใน CT log จึงเห็นแค่ `*`
- ไม่ประกาศ SRV/autoconfig records สำหรับแอปเมล ผู้ใช้กรอก server เองครั้งเดียว
- ชื่อจริงอยู่ใน GitHub secrets และ CDK context บนเครื่องเท่านั้น ไม่อยู่ใน repo, issue หรือ log ของ CI

**ผลที่ตามมา**: ลดการโดนสแกนแบบหว่าน แต่เป็นแค่ชั้นเสริม (security through obscurity) ความปลอดภัยหลักยังเป็น auth, rate limit, MFA และ TLS ตามเดิม ผู้ใช้แอปเมลต้องตั้งค่าเอง

---

<a id="adr-014"></a>
## ADR-014: คนเข้า AWS ผ่าน IAM Identity Center, permission sets เป็นโค้ด

**บริบท**: ใช้ root ทำงานประจำเสี่ยงเกินไป, IAM user มี credential ระยะยาว และ account นี้มี workload อื่นอยู่ด้วย ([ADR-012](#adr-012))

**การตัดสินใจ**
- เปิด AWS Organizations (account นี้เป็น management account) เพื่อใช้ organization instance ของ IAM Identity Center ที่ `ap-southeast-1` เพราะ account instance ให้สิทธิ์เข้า AWS account ไม่ได้
- Stack `MailAccess` สร้าง group `aws-serverless-mail-owners` และ permission set 2 ระดับ
  - `aws-serverless-mail-operator` (session 8 ชม.): `ReadOnlyAccess`, assume ได้เฉพาะ CDK bootstrap role ที่ระบุชื่อ (deploy, file-publishing, image-publishing, lookup), แก้ข้อมูลได้เฉพาะ resource ที่ชื่อขึ้นต้น `aws-serverless-mail-` (Lambda invoke, SQS redrive, DynamoDB, S3, Step Functions), จัดการผู้ใช้ Cognito เฉพาะ pool ที่มี tag `Project` และขอเพิ่ม quota ไม่มีสิทธิ์เขียน SES เพราะ identity และ suppression list ใช้ร่วมกับ workload อื่น
  - `aws-serverless-mail-admin` (session 1 ชม.): `AdministratorAccess` สำหรับ `cdk bootstrap`, แก้ IAM และงานที่ operator ทำไม่ได้
- `MailAccess` deploy ด้วยสิทธิ์ admin โดยตรงเท่านั้น (`CliCredentialsStackSynthesizer`, เปิด termination protection) ไม่อยู่ใน app ที่ CI deploy การ merge เข้า `main` จึงแก้สิทธิ์ของคนไม่ได้
- group ตั้ง `RemovalPolicy.RETAIN` เพราะ membership อยู่นอก stack ลบ group เท่ากับล็อกทุกคนออก
- เพิ่มคนเข้า group ผ่าน CLI/console ชื่อและอีเมลของคนจึงไม่อยู่ใน repo
- ตั้ง MFA ให้ถามทุกครั้งที่ sign in และบังคับลงทะเบียน MFA device
- root ใช้เฉพาะงานที่ต้องใช้ root จริงๆ เท่านั้น

**ผลที่ตามมา**
- **operator ที่ `cdk deploy` ได้ มีสิทธิ์ระดับ admin ทางอ้อม** เพราะ CloudFormation execution role ของ CDK เป็น `AdministratorAccess` stack ใดๆ จึงสร้าง IAM role หรือ Lambda ที่มีสิทธิ์อะไรก็ได้ และ account นี้เป็น management account ที่ SCP ใช้ไม่ได้ สองระดับจึงกันความผิดพลาดและการแก้ตรงผ่าน API/console ได้ แต่ไม่กัน session ของ operator ที่ถูกขโมย ตัวช่วยตอนนี้คือ MFA ทุกครั้ง, session 8 ชม., code review และ CI **แก้แล้วใน [ADR-016](#adr-016)**: execution role ถูกจำกัดสิทธิ์และมี permissions boundary
- ทุก resource ของโปรเจกต์ต้องตั้งชื่อขึ้นต้นด้วย `aws-serverless-mail-` operator ถึงจะแก้ข้อมูลได้ จะบังคับด้วย test ใน #36
- `ReadOnlyAccess` อ่านข้อมูลทั้ง account รวมถึงข้อมูลของ workload อื่น, Organizations และ Identity Center ยอมรับได้เพราะเจ้าของคนเดียวกัน
- ทบทวนเมื่อ: มีคนอื่นเข้าร่วม หรือย้ายโปรเจกต์ไป account แยก

## ADR-015: ตรวจโดเมนที่กำลังตั้งค่าด้วย Lambda ตามเวลา ไม่ใช้ Step Functions

**บริบท**: architecture §6 เดิมวางไว้ให้ Step Functions วนตรวจแต่ละโดเมนทุก 5 นาที จนผ่านหรือครบ 72 ชั่วโมง (#16)

**การตัดสินใจ** (เจ้าของเลือก 2026-12-16)
- EventBridge rule `rate(5 minutes)` เรียก Lambda `aws-serverless-mail-domain-checker` ตัวเดียว ซึ่งตรวจทุกโดเมนที่เป็น `PENDING_DNS` หรือ `VERIFYING` ในรอบเดียว
- สิ่งที่ตรวจ:
  - SES: DKIM ของ identity เอง และ MAIL FROM (`GetEmailIdentity`)
  - MX, SPF และ DMARC ผ่าน DNS-over-HTTPS ของ Cloudflare
- ผล:
  - ผ่านครบและมี DKIM token → `ACTIVE`
  - ผ่านบางส่วน → `VERIFYING`
  - เกิน 72 ชั่วโมงนับจากที่ตรวจครั้งแรก (`checkingSince`) → `FAILED`
  - super admin กด "ตรวจอีกครั้ง" ได้ (`FAILED → VERIFYING`) และนาฬิกาจะเริ่มนับใหม่
- รอบที่ล้มเหลวไม่ retry เพราะอีก 5 นาทีจะมีรอบใหม่ ถ้า Lambda error จะมี alarm
- สถานะเปลี่ยนด้วยเงื่อนไขว่าสถานะยังเป็นค่าเดิม รอบที่ทับกันจึงไม่เปลี่ยนซ้ำและไม่แจ้งซ้ำ

**เหตุผล**:
- มี resource เดียวและโค้ดเดียว เทสต์ได้ครบด้วย Go
- ไม่ต้องเริ่ม state machine ตอนเพิ่มโดเมน ทำให้โดเมนที่เพิ่มด้วย `mailctl` หรือก่อนมีตัวตรวจถูกตรวจด้วยเหมือนกัน
- ค่าใช้จ่ายราว 8,640 invocation ต่อเดือน อยู่ใน free tier

**ผลที่ตามมา**:
- ไม่มีประวัติรายโดเมนใน console ของ Step Functions แต่ทุกการเปลี่ยนสถานะอยู่ใน audit log (actor `domain-checker`)
- log ไม่มีชื่อโดเมนหรืออีเมล มีแค่จำนวน
- ส่งเมลแจ้งจากที่อยู่เดียวกับที่ Cognito ใช้ส่งคำเชิญ (`authMailFrom`) ถ้าไม่ได้ตั้งค่าไว้ จะไม่มีการแจ้ง
  - `ACTIVE`: แจ้งคนที่เพิ่มโดเมนและ domain admin ของโดเมนนั้น
  - `FAILED`: แจ้งเฉพาะคนที่เพิ่มโดเมน เพราะกล่องจดหมายบนโดเมนนั้นยังรับเมลไม่ได้

## ADR-016: จำกัดสิทธิ์ CloudFormation execution role ของ CDK ด้วย policy ของโปรเจกต์และ permissions boundary

**บริบท**: execution role ของ CDK bootstrap เป็น `AdministratorAccess` ใครก็ตามที่ `cdk deploy` ได้ (operator, CI บน `main`) จึงสร้าง role หรือ Lambda ที่มีสิทธิ์อะไรก็ได้ ใน management account ของ Organizations ซึ่ง SCP ใช้ไม่ได้ ([ADR-014](#adr-014), #35) ตอนตรวจ (2026-12-18) ใน ap-southeast-1 มีแค่ stack ของโปรเจกต์นี้ที่ใช้ bootstrap `hnb659fds`

**การตัดสินใจ**
- Stack `MailCdkGuard` สร้าง managed policy 2 ตัว และ deploy ด้วยสิทธิ์ admin โดยตรงเท่านั้นแบบเดียวกับ `MailAccess`
  - `aws-serverless-mail-cdk-execution`: policy เดียวของ execution role
    - service ที่มี resource ชื่อขึ้นต้น `aws-serverless-mail-` (DynamoDB, SQS, SNS, EventBridge rule, S3, Lambda, Logs, SSM `/mail/*`) อนุญาตเฉพาะ resource ของโปรเจกต์
    - API Gateway, CloudFront, Cognito, CloudWatch, Budgets และ SES อนุญาตทั้ง service เพราะ resource มี ID ที่ระบบสร้าง หรือเป็นค่าตั้งของ account
    - IAM แก้ได้เฉพาะ role ที่ชื่อขึ้นต้น `Mail` (CloudFormation ตั้งชื่อตาม stack) หรือ `aws-serverless-mail-` แก้ policy ได้เฉพาะ role ที่มี boundary นี้แล้ว และ `PassRole` ให้ Lambda เท่านั้น
    - อ่าน asset ของ CDK ได้ แต่เขียนไม่ได้
  - `aws-serverless-mail-cdk-boundary`: ครอบ execution role และทุก role ที่มันสร้าง เป็น allowlist คือสิ่งที่ execution policy อนุญาต บวกสิ่งที่ role ของแอปใช้ตอนรัน (deploy role ของ GitHub assume ได้แค่ CDK bootstrap role `deploy` และ `file-publishing` ไม่รวม execution role, lookup หรือ image-publishing ส่วน diff role อ่าน CloudFormation) นอกนั้นห้ามทั้งหมด และมี deny กันไว้อีกชั้นสำหรับ Organizations, Identity Center, account, RAM, `sts:AssumeRoot`, IAM user, การสร้าง role ที่ไม่มี boundary และการถอด boundary
- `lib/app.ts` ใส่ `PermissionsBoundary` ให้ทุก stack ที่ deploy ผ่าน CDK role
- ลำดับ: deploy `MailCdkGuard` → merge ให้ CI ใส่ boundary ให้ทุก role ด้วย execution role เดิม → ตรวจว่าไม่มี role ของโปรเจกต์ที่ไม่มี boundary → `cdk bootstrap` ด้วย `--cloudformation-execution-policies` และ `--custom-permissions-boundary` ถ้าทำ bootstrap ก่อน role เดิมที่ยังไม่มี boundary จะถูก execution role แก้ให้มีสิทธิ์ admin ได้
- ใช้ bootstrap qualifier เดิม เพราะไม่มี workload อื่นใช้ร่วม

**ผลที่ตามมา**
- ทุก role ของแอปต้องมีชื่อตาม pattern และทุก resource type ต้องอยู่ใน execution policy (test ใน `infra/test/cdk-guard-stack.test.ts` บังคับทั้งสองข้อ) service ใหม่ต้องแก้ `MailCdkGuard` แล้ว deploy ด้วยมือก่อน merge
- สิ่งที่ยอมรับไว้:
  - 6 service ที่อนุญาตทั้ง service แตะ resource ประเภทเดียวกันของ workload อื่นได้ รวมถึง SES ที่ใช้ร่วมกัน
  - role ของ project ที่ถูกแก้ trust policy ยังทำได้แค่สิ่งที่ boundary อนุญาต
  - role ที่อยู่ใต้ boundary assume `file-publishing` ได้ จึงเขียน asset ของ CDK ได้ทางอ้อม เพราะ deploy role ของ GitHub ต้องใช้ role นี้
  - `logs:PutResourcePolicy` อนุญาตบน `*` เพราะ access log ของ HTTP API ต้องใช้ และจำกัด resource ไม่ได้
  - `UpdateAssumeRolePolicy`, `UpdateRole`, `DeleteRole` และ `TagRole` ใส่เงื่อนไข boundary ไม่ได้ จึงห้ามสร้าง role ที่ชื่อขึ้นต้น `Mail` หรือ `aws-serverless-mail-` ด้วยมือ และควรรันคำสั่งตรวจใน `docs/deployment.md` เป็นระยะ
  - สร้าง GitHub OIDC provider ใหม่ได้เฉพาะด้วยสิทธิ์ admin
  - CDK bootstrap role อื่น (deploy, file-publishing, lookup) ไม่มี boundary เพราะต้องเขียน asset และส่ง execution role ต่อ ซึ่ง boundary นี้ห้าม แต่ role เหล่านี้ไม่มีสิทธิ์เขียน IAM อยู่แล้ว
- ทางเลือกที่ยังไม่ทำ: ย้าย workload ไป member account ([ADR-012](#adr-012)) ซึ่งจะใช้ SCP ได้
- ทบทวนเมื่อ: มี workload อื่นใช้ CDK ใน account นี้ หรือย้าย account
