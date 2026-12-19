# Deployment

GitHub Actions deploy ผ่าน OIDC (ไม่มี access key) แต่ role ที่ GitHub ใช้ต้องถูกสร้างก่อน
จึงต้อง **bootstrap จากเครื่องตัวเองครั้งแรกครั้งเดียว** หลังจากนั้น merge เข้า `main` แล้วระบบ deploy เอง

## สิ่งที่ต้องมี

- AWS account ([ADR-012](decisions.md#adr-012)) และ login ด้วย AWS CLI ได้
  - ใช้ IAM Identity Center user ที่มีสิทธิ์ admin ไม่ใช้ root user หลัง bootstrap แล้วงาน deploy ทั้งหมดไปทาง GitHub OIDC
- Node.js 26 LTS (ตาม `.nvmrc`), Go (ตาม `backend/go.mod`), GitHub CLI (`gh`)

## 1. Bootstrap (ครั้งแรก)

```bash
aws login                                   # หรือ: aws sso login --profile <profile>
export AWS_REGION=ap-southeast-1
ACCOUNT_ID=$(aws sts get-caller-identity --query Account --output text)

cd infra && npm ci
npx cdk bootstrap "aws://${ACCOUNT_ID}/ap-southeast-1"
npx cdk deploy MailCdkGuard -c alertEmail=you@example.com -c cdkGuard=true   # policy ของ ADR-016 (ยังไม่มีใครใช้)

# Phase 0 stacks: GitHub OIDC roles + budget alerts
npx cdk deploy MailGithubOidc MailFoundation -c alertEmail=you@example.com
```

- ถ้าบัญชีมี GitHub OIDC provider อยู่แล้ว (สร้างซ้ำไม่ได้) ให้เพิ่ม
  `-c githubOidcProviderArn=arn:aws:iam::${ACCOUNT_ID}:oidc-provider/token.actions.githubusercontent.com`
- **จำกัดสิทธิ์ของ CDK (#35, ADR-016)** ทำหลังจาก stack ทั้งหมด deploy ครบแล้วอย่างน้อยหนึ่งรอบ เพราะทุก role ต้องมี boundary ก่อน execution role จะถูกจำกัด:

  ```bash
  # 1. ทุก role ของโปรเจกต์ต้องมี boundary แล้ว: คำสั่งนี้ต้องไม่พิมพ์อะไรออกมา
  for r in $(aws iam list-roles --query "Roles[?starts_with(RoleName,'Mail') || starts_with(RoleName,'aws-serverless-mail-')].RoleName" --output text); do
    aws iam get-role --role-name "$r" --query 'Role.PermissionsBoundary.PermissionsBoundaryArn' --output text | grep -q cdk-boundary || echo "no boundary: $r"
  done
  # 2. bootstrap ใหม่ด้วย policy ทั้งสอง
  npx cdk bootstrap "aws://${ACCOUNT_ID}/ap-southeast-1" \
    --cloudformation-execution-policies "arn:aws:iam::${ACCOUNT_ID}:policy/aws-serverless-mail-cdk-execution" \
    --custom-permissions-boundary aws-serverless-mail-cdk-boundary
  ```

  ย้อนกลับ: รัน `cdk bootstrap` อีกครั้งแบบไม่ใส่สอง flag นี้ (`--cloudformation-execution-policies arn:aws:iam::aws:policy/AdministratorAccess`)
- `MailCdkGuard` และการ bootstrap ใช้สิทธิ์ admin โดยตรงเท่านั้น CI deploy ให้ไม่ได้ ทุกครั้งที่รัน `cdk bootstrap` ต้องใส่ flag สองตัวนี้ ไม่อย่างนั้น execution role อาจกลับไปเป็น `AdministratorAccess`
- ถ้า deploy ล้มเพราะ `AccessDenied` จาก execution role แปลว่า stack ใช้ service ที่ policy ยังไม่มี ให้เพิ่มใน `infra/lib/cdk-guard-stack.ts` (test ใน `infra/test/cdk-guard-stack.test.ts` เช็ก resource type ที่ app สร้างอยู่แล้ว) แล้ว deploy `MailCdkGuard` ใหม่ด้วยมือ
- เปลี่ยนวงเงิน budget ได้ด้วย `-c monthlyBudgetUsd=25` (ค่าเริ่มต้น $10, แจ้งเตือนที่ 80% / forecast 100% / 250%)

## 2. ตั้งค่า GitHub

```bash
output() {
  aws cloudformation describe-stacks --stack-name MailGithubOidc \
    --query "Stacks[0].Outputs[?OutputKey=='$1'].OutputValue" --output text
}
# ARN มี account ID จึงเก็บเป็น secret: runner พิมพ์ค่า variable ลง log สาธารณะ (ADR-013)
gh secret set AWS_DEPLOY_ROLE_ARN --body "$(output DeployRoleArn)"
gh secret set AWS_DIFF_ROLE_ARN   --body "$(output DiffRoleArn)"
gh variable set AWS_DEPLOY_ENABLED --body true   # เปิด job deploy บน main
gh variable set AWS_DIFF_ENABLED   --body true   # เปิด job cdk diff บน PR
gh secret set ALERT_EMAIL --body "you@example.com"
gh secret set AUTH_MAIL_FROM --body "no-reply@example.net"   # ผู้ส่งอีเมลเชิญของ Cognito
gh secret set WEB_DOMAIN --body "<web-host>.example.net"     # ชื่อ host ของ webmail (ADR-013)
gh secret set WEB_CERTIFICATE_ARN --body "arn:aws:acm:us-east-1:…"  # ดูหัวข้อ "Certificate ของ webmail"
```

`ALERT_EMAIL` เป็น secret เพื่อให้ถูก mask ใน log (สำคัญเมื่อเปิด repo เป็น public)

`AUTH_MAIL_FROM` ต้องอยู่บนโดเมนที่ verify ใน SES แล้ว ถ้าไม่ตั้ง Cognito จะส่งจากที่อยู่ของตัวเอง (วันละไม่เกิน 50 ฉบับ) CI จะซ่อนโดเมนนี้ใน job summary ของ `cdk diff`

`WEB_DOMAIN` กับ `WEB_CERTIFICATE_ARN` ต้องตั้งคู่กัน ถ้าไม่ตั้ง webmail จะใช้ได้แค่ชื่อ `*.cloudfront.net` ของ distribution CI จะซ่อนชื่อ host นี้เหมือนโดเมนเมล

## 3. หลังจากนี้

| เหตุการณ์ | สิ่งที่ CI ทำ |
|---|---|
| เปิด/อัปเดต pull request | test + lint + synth ทุกส่วน และ `cdk diff` (read-only role) ลง job summary |
| merge เข้า `main` | test ทั้งหมดผ่านแล้วจึง `cdk deploy --all` ด้วย deploy role |

Deploy role assume ได้เฉพาะ workflow บน `main` และทำได้แค่ assume CDK bootstrap roles. Diff role assume ได้เฉพาะ pull request จาก branch ใน repo นี้ (ไม่รวม fork และ Dependabot) และอ่าน CloudFormation template ได้อย่างเดียว

> Trust condition เทียบค่า `sub` ของ OIDC token แบบตรงทุกตัวอักษร GitHub ใช้รูปแบบ immutable `repo:owner@id/name@id`
> (มี ID ของเจ้าของและ repo จึงกันกรณีลบ repo แล้วสร้างชื่อเดิมใหม่) ถ้า fork ไปใช้ ให้ส่ง prefix ของ repo ตัวเอง:
>
> ```bash
> PREFIX=$(gh api repos/OWNER/REPO/actions/oidc/customization/sub --jq .sub_claim_prefix)
> npx cdk deploy MailGithubOidc -c githubSubjectPrefix="$PREFIX" -c alertEmail=you@example.com
> ```

## 4. ป้องกัน branch `main` (ทำเมื่อ repo เป็น public หรือมี GitHub Pro)

ใครก็ตามที่ push เข้า `main` ได้ จะ deploy ได้ด้วย จึงควรบังคับให้ทุกการเปลี่ยนแปลงผ่าน PR และ CI ก่อน
GitHub Free ใช้ rulesets กับ private repo ไม่ได้ ไฟล์ ruleset จึงเตรียมไว้ใน repo แล้ว:

```bash
gh api -X POST repos/ZoFirsT/aws-serverless-mail/rulesets --input .github/rulesets/protect-main.json
```

Ruleset นี้กันการลบ/force push, บังคับ PR และบังคับให้ job `Backend (Go)`, `Infra (CDK)`, `Web (React)` ผ่าน
เมื่อเปิด public แล้วให้ตั้ง Settings → Actions → "Require approval for all external contributors" ด้วย

## 5. Login ประจำวันด้วย IAM Identity Center ([ADR-014](decisions.md#adr-014))

ตั้งครั้งเดียว (ต้องใช้ root หรือ admin):

1. Console → **IAM Identity Center** ที่ region `ap-southeast-1` → **Enable** (แบบ with AWS Organizations)
   - เลือก **Single-Region instance** (multi-Region บังคับใช้ KMS key แบบเสียเงิน ≈ $2/เดือน เพิ่ม region ทีหลังได้)
2. Settings → Authentication
   - Standard authentication → Configure → ติ๊ก **Send email OTP** (ให้ user ที่สร้างผ่าน CLI ตั้งรหัสผ่านเองได้ ปิดได้หลังตั้งรหัสผ่านแล้ว)
   - Multi-factor authentication → Configure → **Every time they sign in** และ **Require them to register an MFA device at sign in**
3. Deploy group และ permission sets ด้วยสิทธิ์ admin โดยตรง (ครั้งแรกใช้ root, ครั้งต่อไปใช้ `--profile mail-admin`) แล้วเพิ่มตัวเองเข้า group
   CI ไม่ deploy stack นี้ ([ADR-014](decisions.md#adr-014))

```bash
INSTANCE_ARN=$(aws sso-admin list-instances --query 'Instances[0].InstanceArn' --output text)
STORE_ID=$(aws sso-admin list-instances --query 'Instances[0].IdentityStoreId' --output text)
cd infra && npx cdk deploy MailAccess -c identityCenterInstanceArn="$INSTANCE_ARN" -c identityStoreId="$STORE_ID" -c alertEmail=you@example.com

USER_ID=$(aws identitystore create-user --identity-store-id "$STORE_ID" --user-name you \
  --display-name "Your Name" --name GivenName=Your,FamilyName=Name \
  --emails Value=you@example.com,Type=work,Primary=true --query UserId --output text)
GROUP_ID=$(aws identitystore get-group-id --identity-store-id "$STORE_ID" \
  --alternate-identifier '{"UniqueAttribute":{"AttributePath":"displayName","AttributeValue":"aws-serverless-mail-owners"}}' \
  --query GroupId --output text)
aws identitystore create-group-membership --identity-store-id "$STORE_ID" --group-id "$GROUP_ID" --member-id UserId="$USER_ID"
```

4. เพิ่ม profile ใน `~/.aws/config` (ค่าจริงดูได้จาก Identity Center → Settings → AWS access portal URL)

```ini
[sso-session mail]
sso_start_url = https://d-xxxxxxxxxx.awsapps.com/start
sso_region = ap-southeast-1
sso_registration_scopes = sso:account:access

[profile mail]
sso_session = mail
sso_account_id = 111122223333
sso_role_name = aws-serverless-mail-operator
region = ap-southeast-1

[profile mail-admin]
sso_session = mail
sso_account_id = 111122223333
sso_role_name = aws-serverless-mail-admin
region = ap-southeast-1
```

ใช้งานทุกวัน:

```bash
aws sso login --profile mail          # เปิดเบราว์เซอร์ ใส่รหัสผ่าน + MFA
export AWS_PROFILE=mail
cd infra && npx cdk diff -c alertEmail=you@example.com
AWS_PROFILE=mail-admin npx cdk bootstrap   # งานที่ต้องใช้ admin เท่านั้น
```

## ทำงานบนเครื่อง

```bash
make install   # npm ci ของ infra และ web
make test      # Go + CDK + web tests
make lint      # go vet, golangci-lint, type-check, oxlint
make build     # cdk synth + vite build
```

## Certificate ของ webmail (us-east-1)

CloudFront รับเฉพาะ certificate จาก ACM ใน us-east-1 จึงขอ cert นอก CDK ครั้งเดียวด้วย `mail-admin` และส่ง ARN ผ่าน secret แทนการเพิ่ม stack และ bootstrap ใน us-east-1 ทุกอย่างอื่นยังอยู่ใน ap-southeast-1 ใช้ wildcard ตาม [ADR-013](decisions.md#adr-013) เพื่อให้ CT log เห็นแค่ `*`

```bash
export AWS_PROFILE=mail-admin AWS_REGION=us-east-1
ARN=$(aws acm request-certificate --domain-name '*.example.net' --validation-method DNS \
  --tags Key=Project,Value=aws-serverless-mail --query CertificateArn --output text)
aws acm describe-certificate --certificate-arn "$ARN" \
  --query 'Certificate.DomainValidationOptions[0].ResourceRecord'   # CNAME ที่ต้องเพิ่มใน DNS
# เพิ่ม CNAME นั้นใน Cloudflare แบบ DNS-only แล้วรอสถานะ ISSUED (ไม่กี่นาที)
gh secret set WEB_CERTIFICATE_ARN --body "$ARN"
```

- **ห้ามลบ CNAME สำหรับ validate** ACM ใช้ record นี้ต่ออายุ cert เองทุกรอบ (เริ่มต่อได้เมื่อ cert ผูกกับ distribution แล้ว)
- เมื่อ deploy `MailWeb` แล้ว ให้ชี้ชื่อ host ไปที่ output `DistributionDomainName` ด้วย CNAME แบบ DNS-only
- ถ้าลบ `MailWeb` หรือการสร้างครั้งแรกล้มแล้ว bucket `aws-serverless-mail-web-*` ลบไม่ได้เพราะยังมีไฟล์อยู่ ให้ล้าง bucket ก่อน (`aws s3 rm s3://<bucket> --recursive`) แล้วลองใหม่
- Lambda ที่ copy ไฟล์ชื่อ `aws-serverless-mail-web-deploy` (ตั้งไว้ตายตัว) ถ้า CDK รุ่นใหม่ต้องสร้าง function นี้ใหม่ (เช่น เปลี่ยน runtime) แล้ว deploy ล้มเพราะชื่อซ้ำ ให้เปลี่ยน `WEB_DEPLOY_FUNCTION_NAME` ใน `infra/lib/names.ts` ก่อน

## Redrive DLQ ของเมลขาเข้า

เมื่อ alarm `aws-serverless-mail-inbound-dlq` ดังแล้วแก้สาเหตุเรียบร้อย ให้ย้ายข้อความกลับเข้าคิวหลักด้วย profile `mail` (operator):

```bash
export AWS_PROFILE=mail
DLQ_ARN=$(aws sqs get-queue-attributes --queue-url "$(aws sqs get-queue-url --queue-name aws-serverless-mail-inbound-dlq --query QueueUrl --output text)" --attribute-names QueueArn --query Attributes.QueueArn --output text)
QUEUE_ARN=$(aws sqs get-queue-attributes --queue-url "$(aws sqs get-queue-url --queue-name aws-serverless-mail-inbound --query QueueUrl --output text)" --attribute-names QueueArn --query Attributes.QueueArn --output text)

aws sqs start-message-move-task --source-arn "$DLQ_ARN" --destination-arn "$QUEUE_ARN"
aws sqs list-message-move-tasks --source-arn "$DLQ_ARN"
```

- ต้องใส่ `--destination-arn` เสมอ ข้อความที่ถูกส่งเข้า DLQ โดยตรง (ไม่ได้ย้ายมาจากคิวหลักเพราะรับเกินจำนวนครั้ง) ไม่มีข้อมูลว่ามาจากคิวไหน ถ้าไม่ระบุ การย้ายจะล้มด้วย `CouldNotDetermineMessageSource`
- ingest ทำงานแบบ idempotent (`ING#` / `DLV#`) จึง redrive ซ้ำได้โดยเมลไม่ซ้ำ

## ตรวจ deliverability (#25)

ทำหลังเปลี่ยน DNS, SES identity หรือตัวส่งเมล และอย่างน้อยเดือนละครั้ง

1. เปิด [mail-tester.com](https://www.mail-tester.com) แล้วคัดลอกที่อยู่ทดสอบที่ได้ (ใช้ได้ครั้งเดียว)
2. จาก webmail ส่งเมลจริง (มีหัวเรื่องและเนื้อความเป็นประโยค ไม่ใช่ข้อความทดสอบสั้นๆ) ไปที่อยู่นั้น
3. กลับไปที่ mail-tester กด "Then check your score" เป้าหมายคือ **10/10** ถ้าไม่ถึง ดูหัวข้อที่หักคะแนน (SPF, DKIM, DMARC, reverse DNS, blacklist, เนื้อหา)
4. ส่งอีกฉบับไป Gmail ของตัวเอง เปิดเมลแล้วเลือก "Show original" ต้องเห็น `SPF: PASS`, `DKIM: PASS` และ `DMARC: PASS` สำหรับโดเมนผู้ส่ง
5. ดู dashboard `aws-serverless-mail` ใน CloudWatch: `Sender MessagesSent` เพิ่มขึ้น และ reputation ไม่ขยับ

ผลล่าสุด (2026-12-16, #25): mail-tester **6.6/10** ซึ่งเป็นค่าสูงสุดที่โดเมน `.xyz` ทำได้
- ผ่านทุกข้อด้านเทคนิค: SPF pass (custom MAIL FROM), DKIM pass (2048-bit, โดเมนผู้ส่งเอง), DMARC pass (`adkim=s`), rDNS ของ SES, ไม่อยู่ใน blocklist (Hostkarma "yellow" คือ IP ร่วมของ SES เป็นปกติ), เนื้อหาปลอดภัย
- คะแนนที่หัก 3.5 มาจาก SpamAssassin ลงโทษ TLD `.xyz` ล้วนๆ (`FROM_SUSPICIOUS_NTLD`, `FROM_SUSPICIOUS_NTLD_FP`, `PDS_OTHER_BAD_TLD`) แก้ด้วยการตั้งค่าไม่ได้ ถ้าต้องการ 10/10 ต้องใช้โดเมน TLD ทั่วไป (เช่น `.com`)
- ไม่มี `List-Unsubscribe` ได้ เพราะเป็นเมลส่วนตัว ไม่ใช่ mailing list
- รายงาน DMARC (`rua`) ส่งเข้า alias `dmarc@` ที่มีอยู่แล้ว ขั้นต่อไปที่เลือกทำได้: ดูรายงานสัก 2 สัปดาห์ แล้วเปลี่ยน DMARC จาก `p=none` เป็น `p=quarantine` (เปลี่ยน DNS ต้องถามเจ้าของก่อน)

## ลบทุกอย่าง

```bash
cd infra && npx cdk destroy --all
```
