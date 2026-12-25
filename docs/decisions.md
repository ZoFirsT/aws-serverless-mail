# Architecture Decision Records

Short format: **Context → Decision → Consequences → Revisit when**

| ADR | Title | Status |
|---|---|---|
| [001](#adr-001) | Use SES as the MTA to the outside world instead of Postfix on EC2 | Accepted |
| [002](#adr-002) | Use classic SES receipt rules, not Mail Manager | Accepted |
| [003](#adr-003) | Region `ap-southeast-1` | Accepted |
| [004](#adr-004) | DynamoDB single-table on-demand instead of RDS/Aurora | Accepted |
| [005](#adr-005) | Raw MIME on S3 as the source of truth; extract attachments on demand | Accepted |
| [006](#adr-006) | Lambda outside the VPC, no NAT Gateway | Accepted |
| [007](#adr-007) | Cognito Lite for the web + app passwords for IMAP/SMTP | Accepted |
| [008](#adr-008) | Handling nonexistent recipients | Accepted |
| [009](#adr-009) | Search with no fixed cost instead of OpenSearch | Accepted |
| [010](#adr-010) | Go backend shared by Lambda + gateway, React frontend, CDK TypeScript | Accepted |
| [011](#adr-011) | Custom webmail on our own API; IMAP in Phase 2 | Accepted |
| [012](#adr-012) | Separate AWS account + SES à la carte | Amended (2026-12-13) |
| [013](#adr-013) | Hostnames that do not reveal a mail system + wildcard certificate | Accepted |
| [014](#adr-014) | Human access to AWS through IAM Identity Center, permission sets as code | Accepted |
| [015](#adr-015) | Check domains under setup with a scheduled Lambda, not Step Functions | Accepted |
| [016](#adr-016) | Restrict the CDK CloudFormation execution role with a project policy and a permissions boundary | Accepted |
| [017](#adr-017) | Recover passwords with our own code to a confirmed outside address, not Cognito's reset | Accepted |
| [018](#adr-018) | Each domain's own web names as CloudFront distribution tenants | Accepted |
| [019](#adr-019) | New-mail notifications with Web Push from one queue | Accepted |
| [020](#adr-020) | Deleting a mailbox is final: closed at once, erased by the daily job | Accepted |

---

<a id="adr-001"></a>
## ADR-001: Use SES as the MTA to the outside world instead of Postfix on EC2

**Context**: EC2 blocks outbound port 25 by default, and lifting the block requires a request. New EC2 IPs often have poor reputation, so mail lands in spam. Running Postfix + Rspamd + ClamAV needs an always-on instance with 2–4 GB of RAM that we must patch and maintain ourselves.

**Decision**: Use SES to receive mail (receipt rules) and to send mail (SESv2 API). Our code never speaks SMTP on port 25 to anyone.

**Consequences**: (+) No fixed cost, good deliverability from day one, free spam/virus scanning and DKIM signing. (−) Recipients cannot be rejected at SMTP time ([ADR-008](#adr-008)), forwarding to external addresses requires rewriting From, and all tenants share the reputation of the SES account.

**Revisit when**: Inbound mail exceeds ≈ 80,000 messages/month, the point at which running our own inbound MTA becomes cheaper ([cost-estimate](cost-estimate.md)).

---

<a id="adr-002"></a>
## ADR-002: Use classic SES receipt rules, not Mail Manager

**Context**: SES Mail Manager is more capable (recipient address lists, SMTP-time rejection, archiving, add-ons), but it charges $50/month for an ingress endpoint (even in the Closed state) plus $0.15/1,000 messages for processing.

**Decision**: Use the classic receipt rule set: a single rule with no recipient filter, `ScanEnabled`, and S3 + SNS actions.

**Consequences**: Saves $50+/month in exchange for checking recipients in our own code.

**Revisit when**: A customer genuinely needs SMTP-time rejection or legally mandated archiving.

---

<a id="adr-003"></a>
## ADR-003: Region `ap-southeast-1` (Singapore)

**Context**: Users are in Thailand. The Thailand region (`ap-southeast-7`) supports SES sending but **does not support SES email receiving**. Singapore supports it (`inbound-smtp.ap-southeast-1.amazonaws.com`) and has low latency from Thailand.

**Decision**: Place all resources in Singapore (receiving resources must be in the same region as the SES endpoint).

**Consequences**: Low API latency from Thailand and prices slightly higher than us-east-1. The webmail is already served through CloudFront edges in Thailand.

**Revisit when**: SES receiving becomes available in `ap-southeast-7`.

---

<a id="adr-004"></a>
## ADR-004: DynamoDB single-table on-demand instead of RDS/Aurora

**Context**: Mailbox access patterns are well defined and almost entirely key-based (by user → folder → UID). The smallest RDS instance has a fixed cost of ≈ $15+/month. Aurora Serverless v2 can scale to zero but takes several seconds to resume.

**Decision**: A single on-demand DynamoDB table + 2 GSIs (thread, delta sync), PITR, TTL, Streams.

**Consequences**: (+) No idle cost, millisecond latency, free deletes through TTL. (−) Keys must be designed up front, and ad-hoc queries are hard (addressed in [ADR-009](#adr-009)).

---

<a id="adr-005"></a>
## ADR-005: Raw MIME on S3 as the source of truth; extract attachments on demand

**Context**: IMAP must return the exact bytes of the original message. Extracting attachments and storing them separately at ingest doubles the storage.

**Decision**: Store one raw `.eml` per message (shared by all recipients through a refcount) + a small `parsed.json`. Attachments are extracted from the raw message when the user downloads them, then cached in `tmp/` for 1 day. A lifecycle rule moves objects > 128 KB that are older than 180 days to Glacier Instant Retrieval.

**Consequences**: Minimal storage, and the metadata can be rebuilt from S3 whenever it breaks. The first download of an attachment is slightly slower.

---

<a id="adr-006"></a>
## ADR-006: Lambda outside the VPC, no NAT Gateway

**Context**: A NAT Gateway in Singapore costs ≈ $43/month per AZ plus data processing, several times the cost of the whole system in Scenario A. Lambda uses only AWS APIs, which it already reaches through IAM.

**Decision**: Lambdas are not attached to a VPC. The gateway EC2 instance sits in a public subnet (the security group opens only 993/465/587) + VPC gateway endpoints for S3 and DynamoDB (free).

**Consequences**: No fixed networking cost. Security relies on IAM + security groups (there is no database that needs to hide in a private subnet).

---

<a id="adr-007"></a>
## ADR-007: Cognito Lite for the web + app passwords for IMAP/SMTP

**Context**: We want MFA on the web, but IMAP/SMTP cannot carry MFA. Writing our own auth system is a security risk.

**Decision**: Cognito User Pool on the Lite tier (free for 10,000 MAU). The username is the full email address, with an immutable `custom:domain`. Role and status are loaded from DynamoDB on every request (cached for 60 seconds). IMAP/SMTP use app passwords (argon2id) that users create and revoke themselves.

**Consequences**: Production-grade auth at no cost, suspending a user takes effect immediately, and no access-token customization is needed (it requires the Essentials tier).

---

<a id="adr-008"></a>
## ADR-008: Handling nonexistent recipients

**Context**: SES answers 250 OK for every address in a verified domain. If we bounced every such message, we would send bounces to forged senders (backscatter), which destroys reputation.

**Decision**: Ingest calls `SendBounce` (5.1.1) **only when SPF = PASS and DMARC ≠ FAIL**. Otherwise it drops the message silently and increments the `UnknownRecipientDropped` metric. Domains with catch-all enabled deliver to a designated mailbox.

**Consequences**: Legitimate senders still learn that the address is wrong, and no backscatter occurs.

---

<a id="adr-009"></a>
## ADR-009: Search with no fixed cost instead of OpenSearch

**Context**: OpenSearch Serverless has a minimum OCU cost in the hundreds of dollars per month, more than the whole system. Thai has no spaces between words, so generic tokenizers fail to find matches.

**Decision**: Phase 1 uses a DynamoDB query + filter on lowercased fields (substring matching works for Thai). Phase 3 uses a per-user SQLite FTS5 index with the `trigram` tokenizer, stored on S3 and updated through SQS FIFO (one writer per user).

**Consequences**: Search works in both Thai and English at almost no cost. Phase 1 slows down once a mailbox exceeds tens of thousands of messages.

**Revisit when**: There are thousands of users, or advanced relevance ranking is needed.

---

<a id="adr-010"></a>
## ADR-010: Go backend shared by Lambda + gateway, React frontend, CDK TypeScript

**Context**: Mailbox logic (routing, MIME, UID/modseq, store) is needed in both Lambda and the IMAP gateway. Writing it in two languages would lead to drift.

**Decision**: The backend is a single Go module (`internal/` is shared, `cmd/` is split per entrypoint). Lambdas run `provided.al2023` on arm64. The frontend is React + TypeScript, and IaC uses AWS CDK (TypeScript).

**Consequences**: Short cold starts, 128–256 MB of memory is enough, and Go has complete IMAP/SMTP/MIME libraries. The portfolio shows Go, TypeScript and IaC.

---

<a id="adr-011"></a>
## ADR-011: Custom webmail on our own API; IMAP in Phase 2

**Context**: Roundcube/SnappyMail need an always-on IMAP server + PHP server, and they do not showcase our own work.

**Decision**: Write a React webmail with a Roundcube-like feel on our own REST API + delta sync. The IMAP/SMTP gateway comes in Phase 2 and uses the same data.

**Consequences**: Phase 1 has no servers at all, but mobile and desktop mail apps work only after Phase 2.

---

<a id="adr-012"></a>
## ADR-012: Separate AWS account + SES à la carte

**Context**: In a given region, an account can have only one active receipt rule set, and SES reputation is tied to the account. Since July 21, 2026, new accounts start on the Essentials plan, whose outbound pricing is higher than à la carte.

**Decision**: Create a new AWS account in AWS Organizations for this project, then switch SES to à la carte.

**Consequences**: Clear separation of costs and blast radius. Outbound costs $0.10 instead of $0.16 per 1,000 messages (before switching, check each plan's inbound pricing in the console).

**Amendment (2026-12-13)**: The actual deployment uses an existing AWS account, where SES already has production access and there is no active receipt rule set yet.
- Every resource name starts with `aws-serverless-mail` and carries the `Project` tag, to separate costs.
- Before a stack activates the receipt rule set, verify that no other set is active, because activation deactivates the account's current set.
- Keep the SES Essentials plan: below 10,000 messages/month the difference is under $0.60/month, Essentials already includes Virtual Deliverability Manager, and the plan is an account-level setting that affects other workloads.
- Revisit when sending exceeds 100,000 messages/month, or when another workload needs separate SES reputation.

---

<a id="adr-013"></a>
## ADR-013: Hostnames that do not reveal a mail system + wildcard certificate

**Context**: Bots scan for `mail.`, `webmail.`, `imap.` and `smtp.` from wordlists every day, and every TLS certificate is recorded in public Certificate Transparency (CT) logs, so new hostnames are discovered within minutes.

**Decision**
- Name the webmail and gateway hosts with words that do not reveal their function (for example, distributed-systems terms), and make the names configurable rather than hardcoded.
- Use a wildcard certificate `*.<platform-domain>` for both ACM (CloudFront) and Let's Encrypt (gateway, DNS-01), so CT logs show only `*`.
- Do not publish SRV/autoconfig records for mail apps. Users enter the server by hand once.
- The real names live only in GitHub secrets and local CDK context, never in the repo, issues or CI logs.

**Consequences**: Reduces untargeted scanning, but this is only an extra layer (security through obscurity). The primary security controls remain auth, rate limiting, MFA and TLS. Mail app users must configure the server themselves.

---

<a id="adr-014"></a>
## ADR-014: Human access to AWS through IAM Identity Center, permission sets as code

**Context**: Using root for day-to-day work is too risky, IAM users have long-term credentials, and this account also hosts other workloads ([ADR-012](#adr-012)).

**Decision**
- Enable AWS Organizations (this account becomes the management account) to use an organization instance of IAM Identity Center in `ap-southeast-1`, because an account instance cannot grant access to AWS accounts.
- The `MailAccess` stack creates the `aws-serverless-mail-owners` group and permission sets at two levels:
  - `aws-serverless-mail-operator` (8-hour session): `ReadOnlyAccess`; can assume only the named CDK bootstrap roles (deploy, file-publishing, image-publishing, lookup); can modify data only on resources whose names start with `aws-serverless-mail-` (Lambda invoke, SQS redrive, DynamoDB, S3, Step Functions); can manage Cognito users only in pools tagged `Project`; and can request quota increases. It has no SES write permissions, because identities and the suppression list are shared with other workloads.
  - `aws-serverless-mail-admin` (1-hour session): `AdministratorAccess` for `cdk bootstrap`, IAM changes and tasks the operator cannot perform.
- `MailAccess` is deployed only directly with admin credentials (`CliCredentialsStackSynthesizer`, termination protection enabled) and is not part of the app that CI deploys, so a merge to `main` cannot change human permissions.
- The group uses `RemovalPolicy.RETAIN` because membership lives outside the stack; deleting the group would lock everyone out.
- People are added to the group through the CLI/console, so their names and emails never appear in the repo.
- MFA is required at every sign-in, and MFA device registration is enforced.
- Root is used only for tasks that truly require root.

**Consequences**
- **An operator who can run `cdk deploy` effectively has admin privileges**, because the CDK CloudFormation execution role has `AdministratorAccess`. Any stack can therefore create an IAM role or Lambda with arbitrary permissions, and this account is the management account, where SCPs do not apply. The two levels guard against mistakes and direct changes through the API/console, but not against a stolen operator session. Current mitigations are MFA at every sign-in, 8-hour sessions, code review and CI. **Fixed in [ADR-016](#adr-016)**: the execution role is restricted and has a permissions boundary.
- Every project resource must have a name that starts with `aws-serverless-mail-` for the operator to be able to modify its data. A test in #36 will enforce this.
- `ReadOnlyAccess` reads data across the whole account, including other workloads, Organizations and Identity Center. This is acceptable because they all have the same owner.
- Revisit when: someone else joins, or the project moves to a separate account.

---

<a id="adr-015"></a>
## ADR-015: Check domains under setup with a scheduled Lambda, not Step Functions

**Context**: architecture §6 originally had Step Functions check each domain every 5 minutes until it passed or 72 hours elapsed (#16).

**Decision** (owner's choice, 2026-12-16)
- An EventBridge rule `rate(5 minutes)` invokes a single Lambda, `aws-serverless-mail-domain-checker`, which checks every domain in `PENDING_DNS` or `VERIFYING` in one run.
- What it checks:
  - SES: the identity's own DKIM and MAIL FROM (`GetEmailIdentity`)
  - MX, SPF and DMARC through Cloudflare DNS-over-HTTPS
- Outcomes:
  - Everything but the MX record is in place → `ACTIVE` (changed 2026-12-19, see below)
  - Some checks pass → `VERIFYING`
  - More than 72 hours since the first check (`checkingSince`) → `FAILED`
  - A super admin can click "Check again" (`FAILED → VERIFYING`), which restarts the clock
- A failed run is not retried, because a new run starts 5 minutes later. A Lambda error raises an alarm.
- Each status change is conditional on the status still having its previous value, so overlapping runs neither change the status twice nor notify twice.

**Rationale**:
- One resource and one piece of code, fully testable in Go.
- No state machine has to start when a domain is added, so domains added with `mailctl` or before the checker existed are checked as well.
- The cost is about 8,640 invocations per month, within the free tier.

**Consequences**:
- There is no per-domain history in the Step Functions console, but every status change is in the audit log (actor `domain-checker`).
- Logs contain no domain names or email addresses, only counts.
- Notifications are sent from the same address that Cognito uses for invitations (`authMailFrom`). If it is not configured, no notifications are sent.
  - `ACTIVE`: notify the person who added the domain and the domain admins of that domain
  - `FAILED`: notify only the person who added the domain, because mailboxes on that domain cannot receive mail yet

**Update (2026-12-19): the MX record comes last**
- At first a domain also needed its MX record to become `ACTIVE`. The platform bounces mail for a domain that is not `ACTIVE`, so a domain with mail in use elsewhere lost whatever arrived between the MX change and the next check.
- Now everything else activates the domain, and the MX record is the last step. DKIM still proves who controls the domain.
- An `ACTIVE` domain can therefore have its mail elsewhere. The checker follows it, without changing its status, until every record is in place, and the admin pages show what is left.
- "Check now" in the admin pages runs the same check at once, in `λ admin-domains`.

---

<a id="adr-016"></a>
## ADR-016: Restrict the CDK CloudFormation execution role with a project policy and a permissions boundary

**Context**: The CDK bootstrap execution role has `AdministratorAccess`, so anyone who can run `cdk deploy` (the operator, CI on `main`) can create a role or Lambda with arbitrary permissions, in the Organizations management account, where SCPs do not apply ([ADR-014](#adr-014), #35). At the time of review (2026-12-18), only this project's stacks used the `hnb659fds` bootstrap in ap-southeast-1.

**Decision**
- The `MailCdkGuard` stack creates two managed policies and, like `MailAccess`, is deployed only directly with admin credentials.
  - `aws-serverless-mail-cdk-execution`: the only policy of the execution role
    - Services whose resources are named with the `aws-serverless-mail-` prefix (DynamoDB, SQS, SNS, EventBridge rules, S3, Lambda, Logs, SSM `/mail/*`) are allowed only on project resources.
    - API Gateway, CloudFront, Cognito, CloudWatch, Budgets and SES are allowed service-wide, because their resources have system-generated IDs or are account-level settings.
    - IAM can modify only roles whose names start with `Mail` (CloudFormation names them after the stack) or `aws-serverless-mail-`. It can modify policies only on roles that already have this boundary, and `PassRole` is allowed only to Lambda.
    - CDK assets can be read but not written.
  - `aws-serverless-mail-cdk-boundary`: applies to the execution role and every role it creates. It is an allowlist: what the execution policy allows, plus what the app's roles use at runtime (the GitHub deploy role can assume only the CDK bootstrap roles `deploy` and `file-publishing`, not the execution role, lookup or image-publishing; the diff role reads CloudFormation). Everything else is denied, with an extra layer of explicit denies for Organizations, Identity Center, account, RAM, `sts:AssumeRoot`, IAM users, creating roles without the boundary, and removing the boundary.
- `lib/app.ts` sets `PermissionsBoundary` on every stack deployed through the CDK role.
- Order: deploy `MailCdkGuard` → merge so that CI applies the boundary to every role using the existing execution role → verify that no project role lacks the boundary → `cdk bootstrap` with `--cloudformation-execution-policies` and `--custom-permissions-boundary`. If bootstrap ran first, the execution role could modify existing roles that do not yet have the boundary to give them admin permissions.
- Keep the existing bootstrap qualifier, because no other workload shares it.

**Consequences**
- Every app role must be named according to the pattern, and every resource type must be in the execution policy (tests in `infra/test/cdk-guard-stack.test.ts` enforce both). A new service requires changing `MailCdkGuard` and deploying it by hand before merging.
- Accepted trade-offs:
  - The 6 services allowed service-wide can touch resources of the same types that belong to other workloads, including the shared SES.
  - A project role whose trust policy is modified can still do only what the boundary allows.
  - Roles under the boundary can assume `file-publishing` and can therefore write CDK assets indirectly, because the GitHub deploy role needs this role.
  - `logs:PutResourcePolicy` is allowed on `*` because HTTP API access logs need it and it cannot be scoped to a resource.
  - `UpdateAssumeRolePolicy`, `UpdateRole`, `DeleteRole` and `TagRole` cannot take a boundary condition, so roles whose names start with `Mail` or `aws-serverless-mail-` must not be created by hand, and the check commands in `docs/deployment.md` should be run periodically.
  - A new GitHub OIDC provider can be created only with admin credentials.
  - The other CDK bootstrap roles (deploy, file-publishing, lookup) have no boundary, because they must write assets and pass the execution role, which this boundary forbids. These roles have no IAM write permissions anyway.
- Alternative not yet taken: move the workload to a member account ([ADR-012](#adr-012)), where SCPs would apply.
- Revisit when: another workload uses CDK in this account, or the project moves to another account.

---

<a id="adr-017"></a>
## ADR-017: Recover passwords with our own code to a confirmed outside address, not Cognito's reset

**Context**: Until #114 only an admin could reset a forgotten password. Cognito has a self-service reset (`ForgotPassword`), but it sends its code to the user's `email` attribute, which is the mailbox the user cannot open. Pointing that attribute at an outside address would change the sign-in name, and Cognito allows no second address. Its SMS option costs money per message and needs an origination identity.

**Decision**
- A user sets a recovery address outside the platform and confirms it with a code sent there.
- Someone who forgot the password gets a code at that address and takes it for a **temporary password** (`AdminSetUserPassword`, not permanent). The browser signs in with it through SRP, and Cognito asks for a new password, then for the TOTP code, as after an admin's reset. Our API never sees the password the user chooses, and the second factor stays as it was.
- A separate function, `λ recovery`, serves the two routes that need no sign-in. Its role cannot read mail, and cannot remove an authenticator app.
- The public answers are the same, and take at least the same time, whether the account exists or not. An alarm on the function's log replaces the error the caller does not get.
- Wrong codes are not counted per user, since a counter would let anyone block a user's real code. A code has 60 random bits instead, and the routes are throttled.
- An admin's reset removes the recovery address, so that whoever set one in an account they got into cannot come back with it.

**Consequences**
- The recovery address is as good as the password, though not as good as the account: whoever controls it can set a new password and end the sessions, but cannot sign in without the authenticator app.
- Users who set no address still need their admin, and so does anyone who lost the phone.
- Anyone who knows an address can have up to 5 codes a day sent to its recovery address, and so use up that day's codes.
- The codes leave from the platform address. Without one (`authMailFrom`), the function and its routes do not exist.
- Revisit when: passkeys or recovery codes for the authenticator app are added, or Cognito gets a separate recovery address.

---

<a id="adr-018"></a>
## ADR-018: Each domain's own web names as CloudFront distribution tenants

**Context**: Users of every domain open the webmail at one shared address, which means nothing to someone who only knows their own domain (#114). MTA-STS also needs a name in each domain, `mta-sts.<domain>`, with a certificate that other mail servers accept. Both come down to the same thing: HTTPS on names in DNS zones that other people run, added and removed while the platform is running.

| Option | Why not |
|---|---|
| Alternate names on the webmail's distribution | One certificate lists every domain, so each new domain needs a new certificate, a validation record from every domain's owner, and a deploy. Customers also see each other's names in it |
| A distribution for each domain | Needs a validation record per certificate, and minutes to deploy |
| API Gateway custom domains | Also needs a validation record in the domain's zone, and has no redirect without a function |
| A server with Let's Encrypt | There is no server in Phase 1 |

**Decision**
- A multi-tenant CloudFront distribution (`MailHosts`). Each domain has a distribution tenant with its names and a certificate that CloudFront validates over HTTP and renews, so a CNAME record is all the domain's owner publishes.
- The names point to a connection group's endpoint, not to the distribution.
- `mail.<domain>` **redirects** to the shared webmail instead of serving it. Sign-in, cookies, CORS and the content security policy keep one origin.
- `mta-sts.<domain>` serves one policy for all: `mode: enforce`, only the SES inbound endpoint, `max_age` one day. It is served only while SES is the domain's only MX.
- Tenants follow DNS. A function compares them every 5 minutes, instead of an admin's button, so that names removed from DNS also lose their tenant. A name is given up only after it has been gone for an hour: one wrong answer from DNS takes no domain down, and switching a record on and off asks for a certificate an hour at most.
- The function changes only tenants with the project's tag, and can request certificates only through CloudFront (`aws:CalledViaLast`), not from ACM directly.
- The platform stops at 10 tenants, which are free. The 11th would cost 20 USD a month, several times the rest of the platform at this scale ([cost estimate](cost-estimate.md)).

**Consequences**
- The records are optional, and the page says to publish the policy's TXT record only after the names work. Until then senders find a record without a policy, which they ignore but may report.
- A domain that leaves must remove `_mta-sts` a day before its MX record changes. With the usual `max_age` of weeks, a forgotten record would stop its mail for weeks.
- `mail.<domain>` and its certificate are public and lead to the webmail's address, which [ADR-013](#adr-013) keeps discreet. That is the choice of each domain's admin.
- The redirect shows the shared address in the browser. A webmail that stays at the domain's own name is left for later.
- The limit counts every tenant in the account, so another workload's tenants take up room here.
- IAM cannot tell a tag on a new tenant from one on a tenant that exists. The function's role could therefore put the project's tag on another workload's tenant and then change it, though on no other kind of resource. An account that runs other multi-tenant distributions should keep them apart from this one.
- `MailApi` imports the endpoint from `MailHosts`, so CloudFormation refuses to replace the connection group while the API uses it. That is wanted: the group must not be replaced, since other people's DNS points to it.
- The distribution has the webmail's certificate. When that is a wildcard ([ADR-013](#adr-013)), it covers the names of the platform's own domain: CloudFront serves them with it at once and makes no certificate. Every other domain gets its own.
- Certificates that are no longer used stay in ACM. They cost nothing, cannot be exported and expire.
- A suspended domain keeps its names, so that resuming it needs no new certificate.
- CDK has no construct for tenants yet, so the distribution is a `CfnDistribution`.
- Revisit when: more than 10 domains want their names, or the webmail is branded for each domain.

---

<a id="adr-019"></a>
## ADR-019: New-mail notifications with Web Push from one queue

**Context**: Users should learn of new mail while the webmail is closed, on phones too (#28). The first design published an event to an SNS topic, which the IMAP gateway would also read for IDLE.

| Option | Why not |
|---|---|
| SNS topic → SQS | There is one reader until the gateway exists. A topic can be put in front of the queue then |
| Amazon SNS mobile push, or Firebase's SDK | Needs a native app, or another company's library in the page |
| A DynamoDB stream | Every change to the table would start a function, to find the few that are new mail |
| Sending from λ ingest | A slow push service would hold up mail |

**Decision**
- λ ingest and λ sender put `{userId, folder, uid}` on an SQS queue, and λ notifier sends Web Push (VAPID, RFC 8291) with `webpush-go`. The payload is encrypted without padding: a message padded to 4 KB is refused on some Android phones.
- A delivery never fails or repeats because of a notification. One may be lost, which costs nothing but the notification.
- All of a user's devices are one item outside `USR#`. The notifier's role can then change only that, the limit and the new device are one step, and a password reset removes all of them in its transaction. It also notes the time there: a session from before the reset cannot add a device with a token that has not expired yet.
- A custom resource makes the VAPID key and keeps it in Parameter Store as a SecureString under the account's default SSM key. CloudFormation cannot create a SecureString, and a key in the configuration would have to pass through CI.
- Only known push services are accepted as endpoints.
- The notification shows the sender and the subject by default, as mail apps do, and the user can hide them.

**Consequences**
- The key cannot be rotated without every user turning notifications on again. Deleting the stack keeps the parameter for that reason.
- Whoever signs in with a stolen password can add a device and see senders and subjects until the password is reset, which removes it. The list of devices shows it.
- The deployment role can read the key, as it can all of `/mail/*` in Parameter Store (ADR-016).
- Push services learn when a user gets mail, though not from whom or what.
- A browser with a push service that is not on the list cannot be used until the list is extended.
- On an iPhone the user must add the app to the Home Screen first, which is Apple's rule.
- The service worker's words follow the browser's language, since it cannot read the app's own setting.
- Revisit when: the gateway needs the same events for IDLE, webhooks are added, or iOS allows Web Push in the browser.

---

<a id="adr-020"></a>
## ADR-020: Deleting a mailbox is final: closed at once, erased by the daily job

**Context**: A mailbox could only be suspended, so a domain that ever had one could never be deleted, and the mail of someone who left stayed for good (#183). A mailbox can hold more messages than one request can delete, and other addresses may still send their mail to it.

| Option | Why not |
|---|---|
| Delete everything in the request | A big mailbox takes longer than the API's time limit, and a failure halfway leaves a mailbox that works in part |
| A grace period in which the mailbox can be restored | Suspending already is the step that can be undone. A second one would hold the address and the mail of someone who asked for them to be gone, and make "deleted" mean two things |
| Repoint or remove aliases and the catch-all automatically | An alias without a mailbox takes mail and drops it without a word. Where that mail should go is the admin's decision |
| A queue or a state machine that erases the mail | Another resource for something that happens a few times a year. The trash purger already goes through the table every day |

**Decision**
- One transaction closes the mailbox: address, directory entry, principal, state, recovery address and devices go together, with the audit entry. From then on mail to the address bounces, or goes to the catch-all, and the sign-in opens nothing.
- The request names the mailbox by its ID as well as its address. The address is free at once, so a request sent twice could otherwise delete a new mailbox there.
- The Cognito user goes right after, by its sub. If that fails, nobody has to repeat anything: the sign-in opens nothing, and the daily job deletes it. Until then no new mailbox can take it over, because its old owner may still have a session and has its authenticator.
- The mail is erased by the trash purger, from a list of deleted mailboxes, an hour later at the earliest. The janitor then removes the raw messages that nobody else has.
- The API refuses while the catch-all or an alias of any domain points at the mailbox, and names what does. Nobody can delete their own mailbox or a super admin's.
- The webmail makes a slip of the hand harmless: the action is in a menu, not beside the everyday buttons; the dialog starts on Cancel and ignores Enter and clicks beside it; the red button works only after the loss is accepted and the whole address is typed; and suspending is offered in the same place.

**Consequences**
- There is no way back in the product. Copies stay in the table's point-in-time recovery (35 days) and in old versions of the raw mail (30 days after the janitor deletes them), and only an operator can reach those.
- The mail is gone from the table within about a day, or a few days for a very big mailbox, not at the moment of the deletion.
- The address is free at once. A new mailbox with the same address starts empty and gets the mail that people still send to the old owner.
- `λ trash-purger` may now delete Cognito users of the pool and scan the table's keys. It does both only for a mailbox on the list, and the scan is the only way to find thread index entries of messages that were deleted earlier.
- An alias saved while its target is being deleted can end up pointing at nothing, as one that names a missing address always could.
- A Cognito user that was never linked to its mailbox, because the invite failed halfway, is not on the list and stays after the deletion. It opens nothing, and its password was never shown. The next mailbox at that address takes it over with a new password. Deleting it by its email address instead could hit the sign-in of that next mailbox.
- `λ admin-users` may now delete in the partitions it could already write to, which include the users' mail. Its code deletes only the state item there.
- `mailctl` has no command for it: an operator uses the webmail.
- Revisit when: mailboxes must be exported before they go, addresses must stay reserved for a time, or a customer needs a retention period (the rest of #183).
