# Deployment

GitHub Actions deploys through OIDC (no access keys), but the role GitHub uses must exist first.
So you must **bootstrap once from your own machine**. After that, every merge into `main` deploys automatically.

## Prerequisites

- An AWS account ([ADR-012](decisions.md#adr-012)) that you can log in to with the AWS CLI
  - Use an IAM Identity Center user with admin permissions, not the root user. After bootstrap, all deploys go through GitHub OIDC
- Node.js 26 LTS (per `.nvmrc`), Go (per `backend/go.mod`), GitHub CLI (`gh`)

## 1. Bootstrap (first time)

```bash
aws login                                   # or: aws sso login --profile <profile>
export AWS_REGION=ap-southeast-1
ACCOUNT_ID=$(aws sts get-caller-identity --query Account --output text)

cd infra && npm ci
npx cdk bootstrap "aws://${ACCOUNT_ID}/ap-southeast-1"
npx cdk deploy MailCdkGuard -c alertEmail=you@example.com -c cdkGuard=true   # ADR-016 policies (not used by anything yet)

# Phase 0 stacks: GitHub OIDC roles + budget alerts
npx cdk deploy MailGithubOidc MailFoundation -c alertEmail=you@example.com
```

- If the account already has a GitHub OIDC provider (it cannot be created twice), add
  `-c githubOidcProviderArn=arn:aws:iam::${ACCOUNT_ID}:oidc-provider/token.actions.githubusercontent.com`
- **Restrict CDK permissions (#35, ADR-016).** Do this only after every stack has deployed at least once, because every role must have the boundary before the execution role is restricted:

  ```bash
  # 1. Every project role must already have the boundary: this command must print nothing
  for r in $(aws iam list-roles --query "Roles[?starts_with(RoleName,'Mail') || starts_with(RoleName,'aws-serverless-mail-')].RoleName" --output text); do
    aws iam get-role --role-name "$r" --query 'Role.PermissionsBoundary.PermissionsBoundaryArn' --output text | grep -q cdk-boundary || echo "no boundary: $r"
  done
  # 2. Re-bootstrap with both policies
  npx cdk bootstrap "aws://${ACCOUNT_ID}/ap-southeast-1" \
    --cloudformation-execution-policies "arn:aws:iam::${ACCOUNT_ID}:policy/aws-serverless-mail-cdk-execution" \
    --custom-permissions-boundary aws-serverless-mail-cdk-boundary
  ```

  Rollback: run `cdk bootstrap` again with `--no-previous-parameters --cloudformation-execution-policies arn:aws:iam::aws:policy/AdministratorAccess`. This restores the default execution policy and drops the permissions boundary (without `--no-previous-parameters`, bootstrap keeps the previous values)
- `MailCdkGuard` and bootstrapping require direct admin permissions; CI cannot deploy them. Every `cdk bootstrap` run must include these two flags, or the execution role may revert to `AdministratorAccess`
- If a deploy fails with `AccessDenied` from the execution role, the stack uses a service the policy does not cover yet. Add it to `infra/lib/cdk-guard-stack.ts` (the test in `infra/test/cdk-guard-stack.test.ts` already checks the resource types the app creates), then redeploy `MailCdkGuard` by hand
- **Audit trail (`MailAudit`, #114).** A CloudTrail trail of every management event in every region, kept for a year in the `aws-serverless-mail-audit-<account>-<region>` bucket. Like `MailCdkGuard`, it is deployed only by hand with direct admin credentials, and the CDK boundary denies every project role any change to the trail or its bucket. Deploy `MailCdkGuard` first, so the denial is in place before the trail exists:

  ```bash
  npx cdk deploy MailCdkGuard -c alertEmail=you@example.com -c cdkGuard=true
  npx cdk deploy MailAudit -c alertEmail=you@example.com -c audit=true
  aws cloudtrail get-trail-status --name aws-serverless-mail-trail --query IsLogging   # true
  ```

  One trail of management events is free. Only the bucket's storage is paid, which is a few cents a month. The stack has termination protection, and the bucket is kept if the stack is deleted.
- Change the budget limit with `-c monthlyBudgetUsd=25` (default $10; alerts at 80% / forecast 100% / 250%)

## 2. Configure GitHub

```bash
output() {
  aws cloudformation describe-stacks --stack-name MailGithubOidc \
    --query "Stacks[0].Outputs[?OutputKey=='$1'].OutputValue" --output text
}
# The ARNs contain the account ID, so store them as secrets: the runner prints variable values to the public log (ADR-013)
gh secret set AWS_DEPLOY_ROLE_ARN --body "$(output DeployRoleArn)"
gh secret set AWS_DIFF_ROLE_ARN   --body "$(output DiffRoleArn)"
gh variable set AWS_DEPLOY_ENABLED --body true   # enables the deploy job on main
gh variable set AWS_DIFF_ENABLED   --body true   # enables the cdk diff job on PRs
gh secret set ALERT_EMAIL --body "you@example.com"
gh secret set AUTH_MAIL_FROM --body "no-reply@example.net"   # sender of Cognito emails and platform notices
gh secret set WEB_DOMAIN --body "<web-host>.example.net"     # webmail hostname (ADR-013)
gh secret set WEB_CERTIFICATE_ARN --body "arn:aws:acm:us-east-1:…"  # see "Webmail certificate"
```

`ALERT_EMAIL` is a secret so that it is masked in logs (this matters once the repo is public).

`AUTH_MAIL_FROM` must be on a domain already verified in SES. If it is not set, Cognito sends from its own address (at most 50 emails per day). CI hides this domain in the `cdk diff` job summary.

`WEB_DOMAIN` and `WEB_CERTIFICATE_ARN` must be set together. If they are not set, webmail is reachable only at the distribution's `*.cloudfront.net` name. CI hides this hostname the same way it hides the mail domain.

## 3. After setup

| Event | What CI does |
|---|---|
| Pull request opened/updated | test + lint + synth for every part, and `cdk diff` (read-only role) to the job summary |
| Merge into `main` | `cdk deploy --all` with the deploy role, only after all tests pass |

The deploy role can be assumed only by workflows on `main`, and it can only assume the CDK bootstrap roles. The diff role can be assumed only by pull requests from branches in this repo (not forks or Dependabot), and it can only read CloudFormation templates.

> The trust condition matches the OIDC token's `sub` value exactly, character for character. GitHub uses the immutable format `repo:owner@id/name@id`
> (it includes the owner and repo IDs, which guards against a repo being deleted and recreated under the same name). If you use a fork, pass your own repo's prefix:
>
> ```bash
> PREFIX=$(gh api repos/OWNER/REPO/actions/oidc/customization/sub --jq .sub_claim_prefix)
> npx cdk deploy MailGithubOidc -c githubSubjectPrefix="$PREFIX" -c alertEmail=you@example.com
> ```

## 4. Protect the `main` branch (once the repo is public or on GitHub Pro)

Anyone who can push to `main` can also deploy, so require every change to go through a PR and CI first.
GitHub Free does not support rulesets on private repos, so the ruleset file is already in the repo:

```bash
gh api -X POST repos/ZoFirsT/aws-serverless-mail/rulesets --input .github/rulesets/protect-main.json
```

This ruleset blocks deletion and force pushes, requires a PR, and requires the `Backend (Go)`, `Infra (CDK)` and `Web (React)` jobs to pass.
Once the repo is public, also set Settings → Actions → "Require approval for all external contributors".

## 5. Daily login with IAM Identity Center ([ADR-014](decisions.md#adr-014))

One-time setup (requires root or admin):

1. Console → **IAM Identity Center** in region `ap-southeast-1` → **Enable** (with AWS Organizations)
   - Choose **Single-Region instance** (multi-Region requires a paid KMS key, ≈ $2/month; you can add regions later)
2. Settings → Authentication
   - Standard authentication → Configure → check **Send email OTP** (lets users created through the CLI set their own password; you can turn it off once the password is set)
   - Multi-factor authentication → Configure → **Every time they sign in** and **Require them to register an MFA device at sign in**
3. Deploy the group and permission sets with direct admin permissions (root the first time, `--profile mail-admin` after that), then add yourself to the group
   CI does not deploy this stack ([ADR-014](decisions.md#adr-014))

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

4. Add the profiles to `~/.aws/config` (find the real values under Identity Center → Settings → AWS access portal URL)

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

Daily use:

```bash
aws sso login --profile mail          # opens a browser; enter password + MFA
export AWS_PROFILE=mail
cd infra && npx cdk diff -c alertEmail=you@example.com
AWS_PROFILE=mail-admin npx cdk bootstrap   # admin-only tasks
```

## Working locally

```bash
make install   # npm ci for infra and web
make test      # Go + CDK + web tests
make lint      # go vet, golangci-lint, type-check, oxlint
make build     # cdk synth + vite build
```

## Webmail certificate (us-east-1)

CloudFront accepts only ACM certificates from us-east-1, so request the cert once, outside CDK, with `mail-admin` and pass its ARN through a secret instead of adding a stack and a bootstrap in us-east-1. Everything else stays in ap-southeast-1. Use a wildcard per [ADR-013](decisions.md#adr-013) so that CT logs show only `*`.

```bash
export AWS_PROFILE=mail-admin AWS_REGION=us-east-1
ARN=$(aws acm request-certificate --domain-name '*.example.net' --validation-method DNS \
  --tags Key=Project,Value=aws-serverless-mail --query CertificateArn --output text)
aws acm describe-certificate --certificate-arn "$ARN" \
  --query 'Certificate.DomainValidationOptions[0].ResourceRecord'   # CNAME to add to DNS
# Add that CNAME in Cloudflare as DNS-only, then wait for status ISSUED (a few minutes)
gh secret set WEB_CERTIFICATE_ARN --body "$ARN"
```

- **Do not delete the validation CNAME.** ACM uses this record to renew the cert automatically every cycle (renewal can start once the cert is attached to a distribution)
- After `MailWeb` is deployed, point the hostname at the `DistributionDomainName` output with a DNS-only CNAME
- If you delete `MailWeb`, or the first creation fails, and the `aws-serverless-mail-web-*` bucket cannot be deleted because it still contains files, empty the bucket first (`aws s3 rm s3://<bucket> --recursive`) and retry
- The Lambda that copies the files is named `aws-serverless-mail-web-deploy` (a fixed name). If a newer CDK version must recreate this function (for example, after a runtime change) and the deploy fails on the duplicate name, change `WEB_DEPLOY_FUNCTION_NAME` in `infra/lib/names.ts` first

## The domains' own names (`MailHosts`)

`MailHosts` is deployed together with the webmail hostname (`webDomain`), and uses its certificate for the minimum TLS version. A wildcard there also covers the names of the platform's own domain, so a test with that domain says nothing about certificates: use another one for that. Each hosted domain's `mail` and `mta-sts` names point to its `HostsEndpoint` output ([dns-setup](dns-setup.md#optional-its-own-address-and-tls-only-delivery), [ADR-018](decisions.md#adr-018)).

- CloudFront requests the certificates with the permissions of `λ domain-hosts`, so its role and the permissions boundary allow `acm:RequestCertificate`, but only through CloudFront. In an account with an older `MailCdkGuard`, deploy that stack by hand first
- CloudFront works out which certificate covers a tenant's names only when the tenant changes. If `webCertificateArn` is ever set to a certificate that does not cover the platform's own domain, the admin page still says **Working** for that domain, although its names have no certificate. Remove both of its CNAME records for a little over an hour, so that its tenant is made again
- The connection group is kept when the stack changes or is deleted, because the domains' DNS records point to its endpoint. To remove it for good, remove those records, then disable and delete it in the CloudFront console. A stack created again cannot use its name until then
- Distribution tenants are not part of the stack. Before deleting it, disable the schedule `aws-serverless-mail-domain-hosts`, then disable and delete the tenants, or CloudFormation cannot delete the distribution
- A deploy without `webDomain` leaves `MailHosts` as it is: it does not remove the stack

## Redrive the inbound mail DLQ

After the `aws-serverless-mail-inbound-dlq` alarm fires and the cause is fixed, move the messages back to the main queue with the `mail` (operator) profile:

```bash
export AWS_PROFILE=mail
DLQ_ARN=$(aws sqs get-queue-attributes --queue-url "$(aws sqs get-queue-url --queue-name aws-serverless-mail-inbound-dlq --query QueueUrl --output text)" --attribute-names QueueArn --query Attributes.QueueArn --output text)
QUEUE_ARN=$(aws sqs get-queue-attributes --queue-url "$(aws sqs get-queue-url --queue-name aws-serverless-mail-inbound --query QueueUrl --output text)" --attribute-names QueueArn --query Attributes.QueueArn --output text)

aws sqs start-message-move-task --source-arn "$DLQ_ARN" --destination-arn "$QUEUE_ARN"
aws sqs list-message-move-tasks --source-arn "$DLQ_ARN"
```

- Always pass `--destination-arn`. Messages sent to the DLQ directly (rather than moved there from the main queue after exceeding the receive count) carry no record of their source queue. Without it, the move fails with `CouldNotDetermineMessageSource`
- Ingest is idempotent (`ING#` / `DLV#`), so a repeated redrive does not duplicate mail

## Check deliverability (#25)

Run this after changing DNS, SES identities or the mail sender, and at least once a month.

1. Open [mail-tester.com](https://www.mail-tester.com) and copy the test address it gives you (single use)
2. From webmail, send a real email (with a subject and a body written in sentences, not a short test message) to that address
3. Go back to mail-tester and click "Then check your score". The target is **10/10**. If it falls short, check the sections that lost points (SPF, DKIM, DMARC, reverse DNS, blacklist, content)
4. Send another email to your own Gmail, open it and choose "Show original". You must see `SPF: PASS`, `DKIM: PASS` and `DMARC: PASS` for the sender domain
5. Check the `aws-serverless-mail` dashboard in CloudWatch: `Sender MessagesSent` goes up and reputation does not move

Latest result (2026-12-16, #25): mail-tester **6.6/10**, the highest score a `.xyz` domain can reach
- Passes every technical check: SPF pass (custom MAIL FROM), DKIM pass (2048-bit, the sender's own domain), DMARC pass (`adkim=s`), SES rDNS, not on any blocklist (Hostkarma "yellow" is normal for shared SES IPs), safe content
- The 3.5 points deducted come entirely from SpamAssassin penalizing the `.xyz` TLD (`FROM_SUSPICIOUS_NTLD`, `FROM_SUSPICIOUS_NTLD_FP`, `PDS_OTHER_BAD_TLD`). No configuration change can fix this. A 10/10 requires a domain on a common TLD (such as `.com`)
- A missing `List-Unsubscribe` is acceptable, because this is personal mail, not a mailing list
- DMARC reports (`rua`) go to the existing `dmarc@` alias. Optional next step: review the reports for about 2 weeks, then change DMARC from `p=none` to `p=quarantine` (DNS changes require asking the owner first)

## Delete everything

```bash
cd infra && npx cdk destroy --all
```

The key of Web Push notifications stays in Parameter Store (`/mail/aws-serverless-mail/vapid-private-key`), so that a new deploy keeps the devices users turned on. Delete it by hand if the platform is not coming back.
