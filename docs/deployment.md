# Deployment

GitHub Actions deploy ผ่าน OIDC (ไม่มี access key) แต่ role ที่ GitHub ใช้ต้องถูกสร้างก่อน
จึงต้อง **bootstrap จากเครื่องตัวเองครั้งแรกครั้งเดียว** หลังจากนั้น merge เข้า `main` แล้วระบบ deploy เอง

## สิ่งที่ต้องมี

- AWS account แยกสำหรับโปรเจกต์นี้ ([ADR-012](decisions.md#adr-012)) และ login ด้วย AWS CLI ได้
- Node.js 24, Go (ตาม `backend/go.mod`), GitHub CLI (`gh`)

## 1. Bootstrap (ครั้งแรก)

```bash
aws login                                   # หรือ: aws sso login --profile <profile>
export AWS_REGION=ap-southeast-1
ACCOUNT_ID=$(aws sts get-caller-identity --query Account --output text)

cd infra && npm ci
npx cdk bootstrap "aws://${ACCOUNT_ID}/ap-southeast-1"

# Phase 0 stacks: GitHub OIDC roles + budget alerts
npx cdk deploy MailGithubOidc MailFoundation -c alertEmail=you@example.com
```

- ถ้าบัญชีมี GitHub OIDC provider อยู่แล้ว (สร้างซ้ำไม่ได้) ให้เพิ่ม
  `-c githubOidcProviderArn=arn:aws:iam::${ACCOUNT_ID}:oidc-provider/token.actions.githubusercontent.com`
- เปลี่ยนวงเงิน budget ได้ด้วย `-c monthlyBudgetUsd=25` (ค่าเริ่มต้น $10, แจ้งเตือนที่ 80% / forecast 100% / 250%)

## 2. ตั้งค่า GitHub

```bash
output() {
  aws cloudformation describe-stacks --stack-name MailGithubOidc \
    --query "Stacks[0].Outputs[?OutputKey=='$1'].OutputValue" --output text
}
gh variable set AWS_DEPLOY_ROLE_ARN --body "$(output DeployRoleArn)"
gh variable set AWS_DIFF_ROLE_ARN   --body "$(output DiffRoleArn)"
gh secret set ALERT_EMAIL --body "you@example.com"
```

`ALERT_EMAIL` เป็น secret เพื่อให้ถูก mask ใน log (สำคัญเมื่อเปิด repo เป็น public)

## 3. หลังจากนี้

| เหตุการณ์ | สิ่งที่ CI ทำ |
|---|---|
| เปิด/อัปเดต pull request | test + lint + synth ทุกส่วน และ `cdk diff` (read-only role) ลง job summary |
| merge เข้า `main` | test ทั้งหมดผ่านแล้วจึง `cdk deploy --all` ด้วย deploy role |

Deploy role assume ได้เฉพาะ workflow บน `main` และทำได้แค่ assume CDK bootstrap roles. Diff role assume ได้เฉพาะ pull request และอ่านได้อย่างเดียว

## ทำงานบนเครื่อง

```bash
make install   # npm ci ของ infra และ web
make test      # Go + CDK + web tests
make lint      # go vet, golangci-lint, type-check, oxlint
make build     # cdk synth + vite build
```

## ลบทุกอย่าง

```bash
cd infra && npx cdk destroy --all
```
