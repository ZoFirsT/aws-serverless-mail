# Architecture: Paravion

> A multi-domain email system for company use, with webmail and an admin panel similar to Mailu/Roundcube,
> but built on AWS as serverless and event-driven, so that **fixed cost is close to 0** and you pay only for actual usage.
> DNS is on Cloudflare; everything else runs in AWS region `ap-southeast-1` (Singapore).

Related documents: [DNS setup](dns-setup.md) · [Cost estimate](cost-estimate.md) · [Decisions (ADR)](decisions.md) · [Roadmap](roadmap.md)

---

## 1. Goals and scope

### Functional requirements

| # | Requirement | Notes |
|---|---|---|
| F1 | Multiple domains in one system | Add a domain in the admin panel, set DNS as the system instructs, and it works |
| F2 | User accounts are scoped per domain | Log in with the full address `alice@company-a.com`; the admin of domain A cannot see domain B |
| F3 | Webmail | 3-pane like Roundcube: folders, read/compose/reply/forward, attachments, search, star, drag and drop |
| F4 | Admin panel | Super admin (whole system) / Domain admin (own domain only) / User (own settings) |
| F5 | Alias, catch-all, alias domain, forwarding, auto-reply, quota | Same concepts as Mailu |
| F6 | Send and receive mail with external parties reliably, without landing in spam | SPF + DKIM + DMARC pass and align for every domain |
| F7 | Works with mail apps (Thunderbird, iOS Mail, Outlook) | Phase 2: IMAP + SMTP submission gateway |

### Non-functional requirements

| # | Requirement | Target |
|---|---|---|
| N1 | Cost | Very low monthly fixed cost (no idle servers in Phase 1); pay per use |
| N2 | Latency (from Thailand) | Inbox opens in < 500 ms (p95); incoming mail appears in the inbox in < 10 s |
| N3 | Durability | No mail loss: raw MIME on S3 (11 nines), DynamoDB PITR, S3 versioning |
| N4 | Security | tenant isolation, MFA, HTML sanitization, least-privilege IAM, no long-lived keys |
| N5 | Ops | No OS to patch in Phase 1, 100% IaC, deploys through CI |

### Out of scope (at least in the first version)
- Calendars/contacts via CalDAV/CardDAV, POP3, Exchange ActiveSync
- Running our own MTA on port 25 (see [ADR-001](decisions.md#adr-001))

---

## 2. Architecture overview

```mermaid
flowchart LR
    ext["External MTAs<br/>Gmail · Outlook · etc."]
    browser["Browser users<br/>Webmail + Admin"]
    mua["Mail apps<br/>Thunderbird · iOS · Outlook"]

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
    sfn -.->|"check DNS / SES identity"| dns
    mua -->|"IMAPS 993 / SMTPS 465"| gw
    gw --> ddb
    gw --> s3mail
    gw --> sqsout
```

### Six design principles

1. **Let AWS handle the hardest and riskiest parts of email**: SES sends and receives SMTP with the outside world and takes care of IP reputation, TLS, DKIM signing and spam/virus scanning. We write only the mailbox logic.
2. **Event-driven, with a queue at every background step**: SES → SNS → SQS → Lambda, with retries, DLQ and idempotency. No mail is lost even when a Lambda fails.
3. **Raw MIME on S3 is the source of truth**: DynamoDB holds only metadata and indexes. If the metadata breaks, it can be rebuilt from S3.
4. **No idle cost in Phase 1**: no EC2, no NAT Gateway, no RDS, no OpenSearch, no KMS CMK.
5. **One sync primitive**: every mailbox change increments the user's `modseq`. Webmail (delta sync) and IMAP (CONDSTORE) both use it.
6. **Tenant = domain**: every request checks the principal's `domain` against the resource (with automated IDOR tests).

---

## 3. Components

| Component | AWS service | Role | Cost/performance rationale |
|---|---|---|---|
| Inbound MTA | SES Receiving (receipt rules) | Receives SMTP from MX, scans for spam/viruses, checks SPF/DKIM/DMARC, stores to S3 | Pay per message, no fixed cost (Mail Manager charges $50/month per endpoint, so we do not use it) |
| Outbound MTA | SES Sending (SESv2 API) | DKIM signing, sending, bounce/complaint reporting | No port 25 unblock request; AWS manages the IP pool's reputation |
| Mail store | S3 Standard + lifecycle | raw `.eml`, `parsed.json`, temporary attachments | Files > 128 KB older than 180 days move to Glacier Instant Retrieval, ~80% cheaper |
| Metadata/index | DynamoDB on-demand | domains, users, aliases, folders, message index, settings | No idle cost, ms latency, TTL deletes expired data for free |
| Queues | SNS + SQS (+ DLQ) | Decouple ingest/send, retries, absorb load spikes | Within the always-free tier |
| Compute | Lambda (Go, arm64) | ingest, api, sender, events, domains, janitor | Graviton is ~20% cheaper than x86; Go has short cold starts and low memory use |
| API | API Gateway HTTP API | routing + JWT authorizer + throttling | ~70% cheaper than REST API |
| Web hosting | S3 + CloudFront (OAC) | React SPA + reverse proxy `/api/*` (one domain, no CORS) | CloudFront always-free 1 TB/month |
| Auth | Cognito User Pool (Lite) | login, MFA TOTP, password reset | Free up to 10,000 MAU |
| Workflows | Step Functions Standard | domain onboarding (wait for DNS + verify) | Wait states are not billed by time; 4,000 transitions/month free |
| Secrets | SSM Parameter Store (SecureString) | Cloudflare API token (if auto-DNS is enabled) | Free (Secrets Manager charges $0.40/secret/month) |
| Notifications | SQS + Lambda (Web Push) | New-mail notifications even when the web app is closed | ≈ $0, not on the mail receiving path |
| Protocol gateway (Phase 2) | EC2 t4g.nano Spot + Elastic IP | IMAP4rev1/IDLE + SMTP submission (Go) | Stateless, so Spot works; about $6/month including IPv4 |
| Observability | CloudWatch Logs/Metrics/Alarms, Budgets | JSON logs, EMF metrics, DLQ/bounce rate alarms | 14-day log retention; X-Ray not always on |

---

## 4. Inbound flow (receiving mail)

```mermaid
sequenceDiagram
    autonumber
    participant X as External MTA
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
    I->>S3: parse MIME once → put parsed.json
    loop each destination mailbox
        I->>D: allocate UID (folder.uidNext + 1)
        I->>D: TransactWrite message + counters + quota + modseq
    end
    I-->>Q: ack (ReportBatchItemFailures for failed items only)
```

**Key details**

- **One receipt rule for all domains** (no recipient condition), with `ScanEnabled=true` and a single action: S3 + SNS topic. Adding a domain needs no rule change. Ingest decides whether a domain is `ACTIVE`.
- **Envelope recipients** (including BCC) come from `receipt.recipients` in the notification, not from headers.
- **Nonexistent recipients**: SES cannot reject at the SMTP level. Ingest calls `SendBounce` (5.1.1) **only when SPF = PASS and DMARC ≠ FAIL**; otherwise it drops the message silently to avoid backscatter ([ADR-008](decisions.md#adr-008)).
- **Virus = FAIL** deletes the object immediately (the verdict is deterministic, so retries are safe); **Spam = FAIL or DMARC = FAIL** goes to Junk.
- **No recipient in the system** (a domain of another workload, or a nonexistent recipient): the object is not deleted right away, because a retry may still need it, but it is tagged `unrouted=true` so lifecycle deletes it within 30 days. If it is later delivered to a mailbox, the tag is removed.
- **At most one bounce per message**: reserved with `BNC#{sesMessageId}` before calling `SendBounce`. Each domain uses `MAILER-DAEMON@<that domain>`, and the bounce names the address the sender actually used (it does not reveal which mailbox an alias points to).
- **Resilience**: ingest accepts only objects at `inbound/{messageId}` in our own bucket; transient errors are left to SQS retries (5 attempts, then the DLQ, which has an email alarm); near the Lambda timeout it returns the remaining records; ingest runs with a concurrency of 2 (1024 MB memory).
- **Mail probe** (#114, `internal/probe`): every hour `λ mail-prober` sends a message through SES from the platform's address (`authMailFrom`) to a new `mail-probe+{time}` address at the same domain. It must come back through the MX record, the receipt rule, S3, SNS and SQS. Ingest recognizes it (one recipient, the same sender domain, DMARC passed), deletes it and counts `ProbesReceived`. The alarm `mail-stopped` fires when none was counted for 3 hours, and reports again when mail returns. A quiet day is therefore never mistaken for an outage. It covers the platform domain only: another domain whose own MX record is removed is not noticed. The alarm topic must reach an address outside the platform, or the outage hides its own alarm. A new alarm has no probe behind it yet, so it may report once right after the first deploy
- **Dedupe**: SES writes one object per message regardless of the number of recipients. Every mailbox references the same object through a `BLOB#` refcount.
- **Filters (Sieve-lite)**: from/to/subject/header conditions → move/flag/forward/discard, applied before the message is written.
- **Auto-reply (#23)** per RFC 3834 (`internal/autoreply`): after a new message is delivered to the Inbox (not a redelivery), ingest calls the `Responder`, which does the following in order. λ sender offers mail between users of the platform the same way (`internal/newmail`, #114), except automatic replies themselves, so two users who are both away cannot answer each other forever:
  1. Reads the user's `SET#vacation`; it must be enabled and within its date range.
  2. `Skip` replies only to mail that **passes DMARC** and is not spam or a virus. The reply goes to the From address the domain has authenticated, so the sender cannot aim the reply at someone else (the earlier check used SPF on the Return-Path, which an attacker can set). It does not reply to:
     - an empty Return-Path (bounce), or one belonging to a program or bulk mail service (`noreply`, `mailer-daemon`, `bounces+…`, `owner-*`, `*-request`, etc.); the same rule applies to From
     - automated mail, bulk mail or delivery reports (`Auto-Submitted`, `Precedence`, `List-*`, `X-Auto-Response-Suppress`, `multipart/report`)
     - mail with more than one From address
     - mail that does not have the recipient's address in To or Cc
     - mail from the user themselves
  3. Builds and validates the reply (`Validate`), then checks that the user may send as that address (`MaySendAs`); for example, a catch-all address cannot send. All of this happens before the sender is reserved.
  4. `ClaimAutoReply` reserves the sender (`VAC#{userId}` / sha256 of the address, TTL 4 days).
  5. `CountAutoReply` counts in its own counter (`ARC#{userId}` / day), at most 50 per day, separate from the normal send quota, so incoming mail does not consume the user's quota.
  6. Puts the reply in the outbox. If the cap is exceeded or enqueuing fails, the reservation is released.

  The reply:
  - The subject is the user's own, or "Automatic reply". **It never includes the incoming subject**, because the sender controls that subject.
  - It carries `In-Reply-To`/`References` only for IDs with a safe format, plus `Auto-Submitted: auto-replied` and `X-Auto-Response-Suppress: All`.

  The sender re-validates the job (`Job.Auto`) like every other job and accepts only jobs with exactly one recipient and a real `Auto-Submitted` header. It does not store a copy in Sent and does not generate non-delivery reports.

  Limitations:
  - SES cannot send with an empty (null) envelope sender as the RFC recommends, so bounced replies count against sender reputation. The DMARC condition and the daily cap limit the impact.
  - A reply confirms that the address exists (inherent to auto-reply).

  The reply goes out under the user's sender name. A failed reply is logged as a warning only and does not fail delivery. Settings are read through `GET /api/settings/vacation` (webmail) and saved through `PUT` (mailbox function).
- **Forwarding to external addresses (#23)** (`internal/forwarding`): a user can set one destination address.
  - **The address must be verified before use:**
    - `PUT /api/settings/forwarding` (mailbox function) sends a code through the outbox (`Job.Confirm`) to that address. The code is 12 random characters (60 bits, Crockford base32, written `01AB-CD23-WXYZ`, `internal/onetimecode`). It rejects addresses on the platform's own domains and `[IP]` addresses. The sender sends this job type only to that user's pending address.
    - At most 5 codes per day (`FWS#`).
    - The store keeps the code as a hash valid for 1 hour, counts every attempt atomically up to 5, and allows a single use. The hash needs no server secret: whoever could read it would have to try up to 2^60 codes within the hour.
    - `POST …/verify` verifies the code, `DELETE` stops forwarding, and `GET` (webmail) reads the setting.
  - **Ingest forwards only mail that** lands in the Inbox (λ sender also forwards mail from another user of the platform that lands in an Inbox, keyed by its outbound ID, but never an automatic reply. SES never scanned that mail, so it gets the clean verdicts all local mail gets; this is accepted, as the author is a signed-in user held to `MaySendAs` and the send quotas, and the forward address is one the recipient verified), **passes DMARC**, passes the spam check and is not a virus (based on the receipt verdicts, not headers). The copy goes out under the user's domain, so forged mail is never forwarded. Loops are blocked two ways: a per-user marker (`X-Mailbox-Forwarded`, which stores no address) and a From equal to the user's own address, which a forwarded copy always has even if the destination strips the marker.
  - **Duplicate prevention:** reserved by SES message ID (`FWD#`, 7 days), which the sender cannot choose, and capped at 200 per day (`FWC#`), counted after the header rewrite succeeds. If enqueuing fails, the reservation is released.
  - **Retries (#114):** a copy that cannot be queued fails the job after everything else is done (other mailboxes, bounces, the Sent copy), so SQS tries again and, after 5 attempts, the DLQ alarm fires. The retry finds the mail delivered already and offers it for forwarding once more (but never to automatic replies). A copy that was not queued gives back its claim and its place in the daily count. The copy's outbound ID is a hash of the user, the address and the message, so if the first attempt reached the queue after all, the sender finds that ID sent and does not send it twice.
  - **A dead address stops forwarding (#114):** when a forwarded copy bounces because the address does not exist or is turned off (SES subtype `NoEmail`, `Suppressed` or `OnAccountSuppressionList`, or status 5.1.1, 5.1.2, 5.1.3, 5.1.6, 5.1.10 or 5.2.1), or its owner reports it as spam, λ events marks the setting `stopped` and puts one notice in the user's Inbox. A refusal of one message (such as 5.7.1) or a full mailbox does not stop it. The user can confirm the address again. Mail queued before the stop is refused by the sender.
  - **Retention:** nobody keeps a copy of a forward or a code, so their outbound IDs start with `TMP` and the bucket deletes their objects after 30 days. The sender refuses such an ID on any other job. An automatic reply does not have one, because a user of the platform who receives it keeps its object.
  - **`Rewrite`:**
    - Reads headers line by line the same way a real mail reader does (LF with or without a preceding CR, ending at the first empty line)
    - Rejects NUL, bare CR, repeated single-instance fields, and headers over 256 KB
    - Strips previous-hop headers, signatures that would break, Bcc, Message-ID and read-receipt requests
    - Sets From to `"<original sender> via <domain>" <user's address>` and Reply-To to the original sender
    - Keeps every byte of the body
  - SES sends with our MAIL FROM and signs DKIM with the user's domain, so DMARC passes without SRS.
  - **sender:** accepts a `Job.Forward` only with exactly one recipient that is that user's verified address (read from the store every time) and not on a platform-hosted domain. It does not store a copy in Sent and does not generate non-delivery reports.
  - **Super admin aliases that forward to other domains** are still skipped (a pending test item).
- **Thai charset**: supports TIS-620 / windows-874, which older Thai mail systems still send, and converts them to UTF-8 at parse time.

---

## 5. Outbound flow (sending mail)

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
    B->>A: POST /api/uploads (request presigned URL)
    B->>S3: PUT attachment → tmp/ (lifecycle 1 day)
    B->>A: POST /api/send {identity, to, cc, bcc, html, attachments}
    A->>A: check From/alias permission, rate limit, size, recipient count
    A->>Q: enqueue
    A-->>B: 202 Accepted (in Sent with status queued)
    Q->>W: message
    W->>W: build MIME (Message-ID, References, text + html)
    alt recipient in the same system
        W->>W: local delivery through the same code path as ingest
    else external recipient
        W->>SES: SendEmail Raw + ConfigurationSet + tags
    end
    W->>S3: store raw for Sent
    SES-->>E: Delivery / Bounce / Complaint (EventBridge)
    E->>E: update status, create DSN in sender's Inbox, suppression
```

**Guardrails** (critical, because every tenant shares one SES account; a single compromised account could get SES suspended for the whole system)

- From must be the user's address or an alias with the `sendAs` permission.
- Send quotas per user per day and per domain per day (counters in DynamoDB with TTL).
- Recipients per message ≤ 50, size ≤ 25 MB (SES supports up to 40 MB).
- λ events computes bounce/complaint rates per domain. If a threshold is exceeded, it pauses sending for that domain automatically (receiving and sign-in go on) and notifies the super admin.
- SQS → sender uses reserved concurrency so it never exceeds the SES max send rate.
- **Local delivery shortcut**: mail between users in the system skips SES, which saves both sending and receiving costs and is faster.

**Implementation (`internal/outbound`, #19)**

- **Infra (`MailOutbound`, `MailApi`):**
  - `POST /api/send` is served by `λ submit` (its own role): reads the table, `UpdateItem` only on `SNDC#*`, `PutItem`/`UpdateItem` only on `SNDK#*` (idempotency key), `s3:PutObject` only on `outbound/*` and `envelopes/*` (the only role that can write them, so the sender can trust the envelope), `sqs:SendMessage` only on the outbound queue. Default quotas are 200 recipients per user and 1000 per domain per day.
  - Queue `aws-serverless-mail-outbound` (+ DLQ after 5 receives) invokes `λ sender` with batches of 5 and `maxConcurrency` 2 (no reserved concurrency, because the account's concurrency quota is still low, #3).
  - Alarms: DLQ not empty, mail stuck in the queue for over 15 minutes, configuration set bounce rate ≥ 4% and complaint rate ≥ 0.08% (below the 5% and 0.1% at which SES starts reviewing the account).
  - `λ sender`:
    - Reads `outbound/*` and `envelopes/*`, writes `parsed/*` and `dsn/*`
    - Can write to the table only what mailbox delivery needs (`USR#*`, `MID#*`, `BLOB#*`), the `SNT#*` marker, and the automatic reply and forwarding limits (`VAC#*`, `FWD#*`, `ARC#*`, `FWC#*`), restricted by partition, so it cannot change the domain, address or principal data that `MaySendAs` reads.
    - Offers each new local Inbox delivery to automatic replies and forwarding, as ingest does (#114). Those jobs go back through the outbox, so the role can also write `outbound/*` and `envelopes/*` and send to its own queue; every job is checked again when it comes back.
    - Sends with SES API v2 `SendEmail` raw (up to 40 MB; v1 `SendRawEmail` allows only 10 MB, which is not enough for attachments, #18). The role has `ses:SendEmail` and `ses:SendRawEmail` on the account's identities and on configuration set `aws-serverless-mail` (reputation metrics; the event destination comes in #20). `Destination` is the envelope, including Bcc.
    - **Limitation:** the identity resource type of `SendRawEmail` does not support condition keys (no tag filtering), so this role can send as identities of other workloads in the same account (ADR-012). The safeguard is `MaySendAs`, based on data this role cannot change, which the sender checks on every job, whoever wrote its envelope (λ submit, ingest, or the sender itself for automatic replies and forwards). The next fix is to move to SES v2 `SendEmail`, which supports tag filtering, after the existing identities are tagged.
  - The envelope (with Bcc) lives under `envelopes/`, separate from `outbound/`, so anyone who downloads the raw message cannot see who else received it.
  - `λ api` can also read `outbound/*`, to download the raw message of a Sent copy.

- **Who a user can send as (`MaySendAs`):** From must be the user's own mailbox, or an alias that targets the user's mailbox on the same domain as the alias, and the domain must be `ACTIVE` with sending not paused (`sendingPaused`). A suspended user cannot send as any address (`suspended` on their `ADDR#`). Every member of a shared alias can send as that alias. Nested aliases are not followed, and there is no separate `sendAs` field yet. Both the submitter and the sender enforce this rule, so mail queued before a suspension or a pause is not sent: written mail, automatic replies and forwarded copies alike.
- **Daily quotas (UTC):**
  - Counted in recipients, stored in `SNDC#USR#{userId}` and `SNDC#DOM#{domain}` (SK = date, TTL 2 days)
  - Both are incremented in one transaction; if either would exceed its limit, nothing is counted
  - Counted after the MIME is built; if enqueuing fails, the count is refunded (`RefundSend`, best effort)
  - A limit of 0 means no sending at all
- **Message:**
  - At most 50 recipients, and addresses must be ASCII that SES accepts (no IP literals or `#`; the API turns a recipient's IDN domain, such as a Thai one, into punycode first; local part at most 64, full address at most 254)
  - Subject at most 250 characters, recipient or sender names at most 64 characters; no line breaks, control characters or bidi overrides, and names must not contain `=?`
  - text + html at most 1 MiB
  - MIME is built with go-message using quoted-printable, so no line exceeds 998
  - Non-ASCII subjects and names are encoded as short encoded words so lines can be folded
  - Bcc is only in the envelope, never in the headers
  - Message-ID is `<{ulid}@{sender domain}>`
- **Queue:**
  - The raw MIME is stored at `outbound/{id}` and the envelope `{id, userId, from, recipients, submittedAt}` at `envelopes/{id}.json`, in the bucket, where only the submitter can write them
  - SQS carries only `{"id"}`, so anyone who can inject a fake queue message can at most trigger a resend of mail that was already submitted
  - The raw is kept permanently, because the Sent copy and copies delivered to local recipients reference it (except `outbound/TMP…`: forwards and codes, deleted after 30 days)
  - If the object is stored but enqueuing fails, the object is orphaned (lifecycle for this case belongs to the infra PR)
- **λ sender re-validates the job:** the envelope belongs to this id, recipients are lowercase and pass the address rules, From in the MIME matches the envelope, and `MaySendAs` still passes. If not, it drops the job and logs it. If the only reason is that the domain was suspended or its sending paused after the message was queued, the user's Sent copy is kept and a report (5.7.1) in their Inbox says why. A job whose From the user may not use gets neither, because the job may not be theirs; this includes a suspended user's mail.
- **λ sender is safe to retry:**
  - Recipients on hosted domains are delivered through `routing.Resolve` + `Deliver`, the same path as ingest (marker `DLV#{id}`)
  - The rest go through SES (API v2 `SendEmail` raw) once (marker `SNT#{id}`, with up to 4 attempts to write the marker). If it crashes between SES accepting the mail and the marker write, SES may send it again (at-least-once)
  - Permanent SES rejections (`MessageRejected`, `MailFromDomainNotVerified`) are not retried, but the Sent copy is still stored
  - If SES answers with a temporary error (such as a reached daily quota), the queue retries every 6 minutes. On the fifth and last try (`MAX_RECEIVES`) the sender gives up: it keeps the Sent copy, reports the recipients SES did not take (4.4.7) in the user's Inbox, and counts `GaveUp`, which has an alarm. Any other failure of the last try (the table or the bucket is down, or SES did not answer, so it may have the message) still goes to the DLQ for the operators to redrive
  - SES errors are stored as error codes only, because the error messages contain email addresses
  - Finally, it stores a read copy in the sender's Sent (`DLV#{id}:sent`, so it does not collide with a copy sent to oneself)
  - Local recipients that do not exist (5.1.1) or have a full mailbox (5.2.2), and all external recipients when SES rejects at send time (5.7.1, which produces no later event), are counted in the log (without addresses), and the sender delivers one DSN per message (`dsn-{id}-sender`) to the sender's Inbox after storing the Sent copy. Other external recipient failures get a DSN from λ events
  - SES is called with message tag `outbound-id={id}`, and the `SNT#{id}` marker stores `sesMessageId`, `userId`, `domain`, `recipients` (only those sent through SES), `kind` (empty for mail the user wrote; `reply`, `forward` or `code` for mail sent for them) and `sentAt` for λ events. If the store rejects this record, the sender logs it and finishes the job (a retry would send again)

**Delivery events (`internal/sesevents`, `cmd/events`, #20)**

- **Path:** configuration set → EventBridge default event bus (Send, Delivery, DeliveryDelay, Bounce, Complaint, Reject) → rule `aws-serverless-mail-ses-events` (source `aws.ses`, the 6 event types, and our `ses:configuration-set` tag, because the SES account is shared) → SQS (the queue policy allows only this rule to send; a 30-second delay gives the sender time to write `SNT#`) → `λ events` (batch 10, concurrency 2). Untrusted events are dropped with a log entry; the rest retry every 6 minutes, up to 10 times (about 1 hour, longer than the 15 minutes allowed for the sender), then go to the DLQ, which has an alarm. Events that EventBridge cannot deliver to the queue go to the same DLQ.
- **λ events permissions:** writes table items `USR#`, `MID#`, `BLOB#` (status and reports, as in delivery), `EVT#`, `EVC#`, `AUD#`, and on `DOM#` only the `sendingPaused` attribute (via `dynamodb:Attributes`; it also names `status`, which it compares). It does not write `SNT#`. In S3 it can write only `dsn/*` and `parsed/*`. In SNS it can publish only to the alarm topic.
- **Checks before acting:** the source must be `aws.ses`, the event must carry an `outbound-id` tag that `SNT#` knows, and `mail.messageId` must match `sesMessageId` in `SNT#`. Only what `SNT#` recorded is trusted: recipients not in `recipients` are dropped, the counting date is `sentAt`, and records written before #20 (without `recipients`) cause the event to be dropped. If `SNT#` or the Sent copy does not exist yet within 15 minutes of sending, the event is retried (the sender may not have finished writing). After that, or if the timestamp is in the future, it is dropped. An automatic reply, a forward or a code (`kind`) has no Sent copy: its events only count toward the rates, and can turn forwarding off (section 4).
- **Status on the Sent copy:** attribute `delivery` = map of recipient → `{status, at, detail}`, where status ranks `delayed` < `delivered` < `bounced`/`rejected` < `complained`. A weaker status never overwrites a stronger one (events can arrive out of order). Every change bumps the message's and the user's modseq in one transaction (visible to delta sync). The copy is found through the `DLV#{id}:sent` marker, which now also stores `folderId` and `uid`. If the user has moved or deleted the copy, it is not updated (an accepted limitation). `detail` is truncated to a single line of 200 bytes.
- **DSN:** bounces (all types) and rejects produce an RFC 3464 report (`multipart/report; report-type=delivery-status`, From `mailer-daemon@<sender domain>`, `Auto-Submitted: auto-replied`, In-Reply-To the original), stored raw at `dsn/{id}` and parsed at `parsed/{id}.json`, then delivered to the sender's Inbox. The report ID derives from a hash of the set of failed recipients (not from an event ID), so it is sent once per recipient set. The remote server's message is flattened to a single line (the machine-readable part is ASCII). A full or deleted mailbox does not receive the report.
- **Per-domain rates:** counts `EVC#{domain}` / send date (`sent` = number of `recipients` in `SNT#`, counted once per message; `bounced` = hard bounces not caused by the suppression list; `complained`). Bounces and complaints are counted once per (type, SES message, recipient) using `EVT#{key}` (TTL 15 days), so forged or duplicate events can raise the rate by no more than the real number of recipients.
- **Automatic pause:** after a bounce or complaint, if the last 7 days had at least 100 recipients and either bounces ≥ 5% (and at least 10) or complaints ≥ 0.3% (and at least 3), an `ACTIVE` domain gets `sendingPaused` (actor `platform`, audit `domain.update`) and the alarm topic is notified once. The minimums keep one complaint or a few mistyped addresses from stopping a small domain. Only sending stops: the domain keeps its status, so it still receives mail and its users sign in. Queued mail is not sent (`MaySendAs`), and the API answers a send with 409 `sending_paused`. A super admin resumes sending (`PATCH /admin/domains/{d}` with `{"sendingPaused": false}`, or the Overview tab). The next bounce or complaint is judged on the same 7 days, so the cause must be fixed first.
- Logs contain only the outbound ID, user ID, event type and domain name, with no email addresses.

---

## 6. Domain onboarding ("set DNS and it works")

```mermaid
stateDiagram-v2
    [*] --> PENDING_DNS: admin adds domain (CreateEmailIdentity)
    PENDING_DNS --> VERIFYING: set DNS in Cloudflare or click auto-setup
    VERIFYING --> ACTIVE: DKIM and MAIL FROM pass, SPF and DMARC correct
    VERIFYING --> FAILED: over 72 hours
    FAILED --> VERIFYING: click recheck
    ACTIVE --> SUSPENDED: super admin suspends
    SUSPENDED --> ACTIVE: unsuspend
```

1. The super admin enters a domain name (`POST /admin/domains`) → `λ admin-domains` first calls `CreateEmailIdentity` (Easy DKIM RSA-2048, tag `managed-by=aws-serverless-mail`) + `PutEmailIdentityMailFromAttributes` (`bounce.<domain>`) + `PutEmailIdentityFeedbackAttributes` (email feedback forwarding off: the platform writes its own delivery reports from SES events, so SES's bounce emails would reach the sender twice), then saves the domain as `PENDING_DNS` with its DKIM tokens. SES must come first: IAM does not allow reading identities without our tag, even when the identity does not exist yet (the result is AccessDenied, not NotFound), so creating it is the only way to learn that the name is free. If SES has an identity with this name that is not ours (for example, from another workload in the account), the result is 409 and nothing is saved. If it is our identity from an earlier attempt, the system reuses it. The name `bounce.<a hosted domain>` (that domain's MAIL FROM) is rejected. If saving the DKIM tokens fails, call `POST /admin/domains/{d}/identity` again.
   - Besides the automatic checker (step 4), a super admin can set the domain to `ACTIVE` manually with `PATCH /admin/domains/{d}`, but only when the identity's own DKIM is `SUCCESS` and the DKIM tokens are already in the table (it does not use `VerifiedForSendingStatus`, because a subdomain inherits that status from a verified parent domain without setting its own DNS).
2. The UI shows the DNS records in two steps, each record with its state and a copy button, and a button to download a **BIND zone** file (Cloudflare can import it in one click).
   - Step 1 verifies the domain: every record but the domain's MX. Step 2 moves the mail: the MX record. Mail that reaches the platform before the domain is `ACTIVE` is bounced, so the MX record comes last, and the zone file holds it only while the domain is `ACTIVE`.
   - The page reads the domain again every 30 seconds while the checker still follows it.
3. **Auto-setup option**: paste a Cloudflare API token (`Zone.DNS:Edit` permission on that zone only); the system creates all records (`proxied=false`), and the token can then be deleted.
4. **Domain checker** (#16, [ADR-015](decisions.md#adr-015)): EventBridge invokes `λ domain-checker` every 5 minutes.
   - Checks every domain in `PENDING_DNS` or `VERIFYING`, and every `ACTIVE` domain whose last check did not find all records (most often the MX record, the last step). An `ACTIVE` domain never changes status here:
     - `GetEmailIdentity`: the identity's own DKIM and the MAIL FROM status. SES decides on the DKIM records and the MAIL FROM MX record; until it has seen them, a DNS lookup of each record says why
     - MX, SPF (of the domain and of its MAIL FROM domain, which SES does not check) and DMARC via DNS-over-HTTPS (Cloudflare); there must be exactly one SPF record and one DMARC record, and no other MX host
   - Stores what it found of each record in the domain's `#META` (`dnsCheck`: the time, and `found`, `waiting` for SES, `missing`, `different` or `duplicate` per record), for the admin pages. A failed lookup stores nothing, so the last good check stays. For an active domain whose SES identity the platform did not create, SES's view cannot be read, and DNS alone decides
   - Results:
     - Everything but the MX record is in place → `ACTIVE`; email the person who added the domain and the domain admins, and say so if the mail still has to move
     - Something is published → `VERIFYING`
     - More than 72 hours since the first check (`checkingSince`) → `FAILED` (7 days while the DNS lookups themselves fail, so that an outage of the resolver fails no domain); email the person who added the domain
   - **Check now** (`POST /admin/domains/{d}/check`, super admins and the domain's own admins): `λ admin-domains` runs the same check for one domain, at most once in 30 seconds (`dnsCheckAsked`, a conditional write) and not while the last check is that recent. It can activate the domain but never fails it, and it emails nobody: whoever asks sees the outcome
   - A super admin can click "Check again" (`PATCH {"status":"VERIFYING"}`), which restarts the clock. The manual activation button still works as before.
   - Every change goes to the audit log (actor `domain-checker`), and logs contain no domain names or email addresses.
5. Full record details: [dns-setup.md](dns-setup.md)
   - **A domain's own names** (#114, [ADR-018](decisions.md#adr-018), `internal/domainhosts`, stack `MailHosts`): an active domain can publish `mail.<domain>`, which redirects to the webmail, and `mta-sts.<domain>`, which serves the policy that makes other servers deliver over TLS only. Both are CNAME records to one CloudFront connection group.
     - What the names answer is the same for every domain, so it is one CloudFront Function on a multi-tenant distribution. Each domain has a *distribution tenant* there, with its names and a certificate that CloudFront validates and renews
     - EventBridge invokes `λ domain-hosts` every 5 minutes. It looks the records up as the domain checker does, and takes one step for each domain: create the tenant, wait for the certificate, attach it. Names that the distribution's own certificate covers need no other, which is the case for the platform's own domain when the webmail has a wildcard. A name that no longer points here is given up after an hour. A tenant with no names left is then disabled, and deleted in a later round, as is the tenant of a deleted domain
     - `mta-sts` is served only while the domain's MX is the platform's alone, because the policy (`mode: enforce`, `max_age` one day) turns every other server away
     - The result is in the domain's `#META` (`hosts`: the time, the state of each record, and `waiting`, `issuing`, `ready`, `refused`, `taken` or `full`). The admin page shows it, and says to publish the TXT records only after the names work
     - At most 10 tenants, counting every one in the account, because the 11th costs money: later domains are told `full`. A refused certificate is asked for again after a day
     - The role can create, change and delete only tenants that carry the project's tag, write only the `hosts` attribute, and request certificates only through CloudFront. The log has counts and error codes, no domain names
6. **Alias domain**: a super admin sends `PATCH /admin/domains/{d}` with `{"aliasOf": "<primary>"}` (`""` = revert to a normal domain). Mail to `name@d` goes to `name@<primary>`.
   - Only a domain with no mailboxes, no aliases and no other domain pointing at it can become an alias (409 `domain_in_use`)
   - The target must be a normal hosted domain, so nesting is one level deep at most. The store checks this in the same transaction
   - An alias domain has no catch-all of its own, and the store does not allow mailboxes or aliases on an alias domain (it checks `#type` in the same transaction as the create), so no address on an alias domain can misroute mail
   - Only an empty domain becomes an alias (409 `domain_in_use`). The store first *holds* the domain (`emptyingSince` on `DOM#`, which makes creates refuse it), then looks for mailboxes, aliases and alias domains, then writes the change on condition that the hold is still its own. A mailbox created at the same moment therefore either stops the change or is refused. A hold left by a crash runs out after a minute
   - The change also checks the previous `aliasOf`; if someone else changed it first, the result is 409
   - It must still be created with `POST /admin/domains` and needs DNS like a normal domain (SES must verify it before it can receive mail)
   - Routing delivers mail only when both the alias domain and its target are `ACTIVE`
7. **Deleting a domain**: a super admin sends `DELETE /admin/domains/{d}`; the admin page asks for the domain's name first.
   - Only an empty domain goes (409 `domain_in_use`), by the same hold as for an alias. Its mailboxes are deleted one by one first ([ADR-020](decisions.md#adr-020))
   - While the domain is held, its SES identity is deleted first, then `#META` and the registry entry in one transaction with the audit entry. If SES fails, nothing changes; if the transaction fails, a second try finds the identity gone and finishes
   - An identity without our tag is left as it is, and the domain is deleted all the same (a missing identity looks the same, see step 1)
   - The audit log stays until its entries expire. The domain's DNS records are the admin's to remove
8. Domains added before the admin API existed (with `mailctl domain add`) have no DKIM tokens in the table. Run `mailctl domain dns-sync <domain>` to copy the Easy DKIM tokens and the MAIL FROM label from SES (`GetEmailIdentity`, read-only) into `#META`, so the admin API can show the DNS table.

---

## 7. Authentication & multi-tenancy

- **Cognito User Pool (Lite)**: username = full email address, attribute `custom:domain` (immutable)
- Login via SRP from our own login page (custom UI, not the Hosted UI) → access token → API Gateway JWT authorizer
- `λ api` loads the principal from DynamoDB by `sub` (cached in memory for 60 seconds) and gets the current role + domain + status. A suspension or role downgrade takes effect within 60 seconds (the cache lifetime), and at once for changes, admin routes and download links (§9), without access token customization (that feature requires the Essentials tier).
- **Sign-in guard** (`λ signin-guard`, a `V1_0` Pre Token Generation trigger, which the Lite tier supports): Cognito calls it after the password and MFA checks pass, and every time a token is renewed with a refresh token. If the Lambda returns an error, no token is issued.
  - Rejects when there is no `SUB#`, the user is not `ACTIVE`, `custom:domain` does not match the principal, the domain status is not `PENDING_DNS`/`VERIFYING`/`ACTIVE`/`FAILED` (domain admins must be able to log in during onboarding), or the table cannot be read (fail closed)
  - Does not modify any token claim. The client sees a generic message; the reason goes to the log with the sub
  - Because it runs after the password check, someone who does not know the password cannot tell whether an account is suspended or does not exist. That is why it does not use the Pre-authentication trigger, which runs before the password check and does not run on refresh
  - Tokens already issued stay valid until they expire, so suspension must also be checked in `λ api` on every request (the item above), and `AdminUserGlobalSignOut` is called on suspension
- **Creating users**: admins use `POST /admin/domains/{d}/users` (§9). Operators use `mailctl user add [--role …]` to create the mailbox, the Cognito user (`AdminCreateUser`) and `SUB#`, and print the temporary password. `mailctl user invite` creates a login for a mailbox that has none, retries after an earlier failure, or changes the role (omitting `--role` keeps the current role). Neither command lifts a suspension; both require the domain to exist, and they link a login to a mailbox only when the email addresses match.
- **Roles**: `SUPER_ADMIN` (whole system), `DOMAIN_ADMIN` (own domain only; a domain can have several), `USER`
- **MFA**: TOTP is mandatory for **everyone** in the pool (`MfaConfiguration: ON`, #49, as the owner chose). Cognito walks users through TOTP setup at first sign-in (the `CONTINUE_SIGN_IN_WITH_TOTP_SETUP` step), so no account gets a token with a password alone, and new admins are not locked out.
- **IMAP/SMTP (Phase 2)** uses **app passwords** (argon2id hash in DynamoDB), separate from the web password, so they work alongside MFA and can be revoked per device, as in Gmail/Fastmail.
- **First password and resets**: no invitation is emailed, because it would go to the new mailbox, which nobody can open yet. The server generates a temporary password (about 92 bits, no look-alike characters) and returns it once, for the admin to pass on by another channel. It is valid for 3 days and must be replaced at the first sign-in. An admin can reset a forgotten password the same way, or remove a lost authenticator app (`AdminDeleteSoftwareToken`), after which Cognito asks for a new one at the next sign-in. Both end every session: refresh tokens stop at once, an access token within 15 minutes. With both resets an admin could sign in as the user, so each is written to the audit log before Cognito is changed, and an admin must confirm who is asking.
- **Password recovery** (#114, [ADR-017](decisions.md#adr-017)): a user can set a recovery address outside the platform, confirmed with a code sent to it. Someone who forgot the password asks for a code on the sign-in page ("Forgot your password?"), which goes to that address, and takes it for a temporary password. The sign-in then goes on as after an admin's reset: Cognito asks for a new password, then for the authenticator app's code. Without a recovery address, the admin still resets it.
  - The answers never say whether an account exists: the same 202 for every address, a wrong code for every other failure, and at least 3 seconds for each. Work for a real account that takes longer is given up and logged as an error, and a wrong code starts no transaction, whose conflicts would show.
  - A code is 60 random bits, good for an hour and once. The table holds only its hash, tied to the recovery address it was sent to. A used code voids the others, as does a new address.
  - At most 5 reset codes a day for each user, and 5 codes to confirm an address. Anyone can ask for a reset code, so someone can use up a user's codes for the day; the admin can still reset the password.
  - A used code ends every session. The mailbox gets a notice, and the audit log a `user.password_recover` entry.
  - The mailbox also gets a notice when a recovery address is set or removed, and the address that stops being used gets one too.
  - **An admin's reset of the password or the authenticator app removes the recovery address.** Otherwise someone who got into an account and set their own address could come back after the reset.
- **Stack `MailAuth`**: user pool `aws-serverless-mail-users` (tagged `Project`, because the operator's cognito-idp permissions depend on this tag), app client `aws-serverless-mail-web` (SRP only, no secret, no OAuth, cannot write `custom:domain`; `email` must be in the write attributes because Cognito requires required attributes to be writable, but `email` is immutable and sign-up is disabled, so nobody can change it), access/ID tokens 15 minutes (API Gateway cannot revoke access tokens, so a short lifetime limits the damage of a leaked token), refresh token 7 days
  - `λ signin-guard` has only `dynamodb:GetItem` on the table, with a 5-second timeout (Cognito's limit)
  - Rejections are Lambda errors by design, so there is no alarm on Errors. Instead, alarms fire on the `sign-in check failed` log (table unreadable) and on Throttles, because either one blocks everyone from logging in
- **Stack `MailApi`**: HTTP API `aws-serverless-mail-api` with route `GET/POST/PUT/PATCH/DELETE /api/{proxy+}` to `λ api` (payload 2.0). Paths without a handler get 404 from `λ api`.
  - Every route but two goes through the Cognito JWT authorizer (issuer = user pool, audience = web client), and `λ api` checks `client_id`/`iss` again as a second layer
  - Stage `$default` throttles at 10 rps, burst 20 (the account's Lambda concurrency is still 10, #3), with an alarm on 5 or more 5xx responses in 5 minutes
  - The stage access log is at `/aws/vendedlogs/aws-serverless-mail-api-access` (90-day retention) and records every request, including those the authorizer rejects. It keeps only requestId, IP, route, status, `sub` and error; no email addresses, headers, paths or query strings
  - The two routes without the authorizer are those for a forgotten password (`POST /api/recovery/code` and `/password`). They have their own throttle, 1 rps with a burst of 5, for everybody together
  - Throttling is per stage, and requests with invalid tokens count too. Defending against a flood would need WAF, which is not worth it for now
  - `λ api` reads with `dynamodb:GetItem`/`BatchGetItem`/`Query` on the table (`BatchGetItem` for the admin user list, which joins `#STATE` and `SUB#`), and its writes are scoped by partition (`dynamodb:LeadingKeys` and `Null` conditions): `PutItem`/`DeleteItem` on `ADDR#*` and `ALS#*`, `PutItem` only on `AUD#*` (the audit log is append-only: no overwrite, no delete), and `ConditionCheckItem` only on `DOM#*` and `SUB#*`. So if `λ api`, the function that reads and renders mail, is compromised, it cannot change domain status, catch-alls, mailboxes, principals or mail
  - `λ admin-users` (#15, separate function and role) handles only the user write routes. It can read the table and has no permission to read mail in S3. It writes `PutItem` on `AUD#*` and `DELETED`, `PutItem`/`UpdateItem`/`DeleteItem` on `ADDR#*`, `MBX#*` and `USR#*`, `UpdateItem`/`DeleteItem`/`ConditionCheckItem` on `SUB#*`, `DeleteItem` on `RCV#*`, `UpdateItem` on `PUSH#*`, and `ConditionCheckItem` on `DOM#*`. IAM cannot scope by sort key, and `USR#{id}` also stores mail, so this role could in theory overwrite or delete mail; that is why it is kept apart from the function that touches mail content. Cognito: `AdminCreateUser`/`AdminGetUser`/`AdminSetUserPassword`/`AdminDeleteSoftwareToken`/`AdminUserGlobalSignOut`/`AdminDeleteUser` on the project's user pool only
  - `λ api` has `s3:GetObject` on `parsed/*`, `inbound/*`, `outbound/*`, `dsn/*` and `drafts/*` (raw download links are signed with these credentials). There is no `ListBucket`, so a missing file returns AccessDenied instead of NoSuchKey
  - `λ admin-domains` (#15, separate function and role) handles only the 4 domain write routes and "check now", which looks DNS up over HTTPS. It can read the table and has no access to mail or Cognito. It writes `PutItem`/`UpdateItem`/`DeleteItem` on `DOM#*` (now only `#META`, after the entries moved out in #62, #63), `PutItem`/`DeleteItem` on `DOMAINS`, `PutItem` on `AUD#*`, and `ConditionCheckItem` on `ADDR#*` (the catch-all must exist), `DOM#*` and `SUB#*`. SES: `CreateEmailIdentity`/`TagResource` only when the request carries the tag `managed-by=aws-serverless-mail`, and `GetEmailIdentity`/`PutEmailIdentityMailFromAttributes`/`PutEmailIdentityFeedbackAttributes`/`DeleteEmailIdentity` only on identities with this tag. Limitation: IAM cannot distinguish `TagResource` at creation from tagging an existing identity, so a compromised function could tag an identity of another workload in the account, then change or delete it (the code never does). The platform's own identity, which Cognito sends from, is out of reach: an explicit deny covers tagging and deleting it
  - `λ recovery` (#114, separate function and role, only when the platform sender is set) handles the two public routes and the settings of the recovery address. Its reads are scoped by partition as well, unlike the other functions': `GetItem` on `MBX#*`, `SUB#*`, `DOM#*` and `RCV#*`, so it can read no mail. It writes `RCV#*`, the daily counts `RCVA#*` and `RCVP#*` (`UpdateItem`), `PutItem` on `AUD#*` and `ConditionCheckItem` on `SUB#*`. In Cognito it has only `AdminSetUserPassword` and `AdminUserGlobalSignOut`, so it cannot remove an authenticator app. It sends mail only from the platform address
  - The web app calls the API through CloudFront `/api/*` (stack `MailWeb`), so no CORS is needed. The execute-api URL (output `ApiUrl`) can still be called directly and is protected by the same authorizer
- **Stack `MailWeb`**: a single CloudFront distribution, so the browser sees only one origin.
  - The default behavior (`*`) serves files from bucket `aws-serverless-mail-web-<account>-<region>` through OAC. The bucket is private and TLS-only.
    - CloudFront Function `aws-serverless-mail-web-spa` rewrites every path to `/index.html` except real files: everything under `/assets/` (a missing asset returns an error, not the web page) and known root files such as `/favicon.svg`. Routes containing dots, such as `/domains/example.net`, therefore work. Custom error pages are not used because they would override the API's 403/404
    - The bucket is deleted with the stack because it can be rebuilt from git (with RETAIN, the fixed name would prevent re-creation)
  - `/api/*` forwards to the HTTP API without caching. It forwards every header except `Host` (API Gateway returns 403 when it receives another host's Host header) and can forward `Authorization` because caching is disabled. It accepts all methods (#15). No CSRF protection is needed because the API accepts only a bearer token in a header and uses no cookies
    - Policy `aws-serverless-mail-api-security` adds `Cache-Control: no-store` to errors that API Gateway generates itself (401 from the authorizer, 429) without overriding the handler's headers
  - The same set of security headers applies to both behaviors (`aws-serverless-mail-web-security` and `-api-security`)
    - HSTS 2 years, `X-Frame-Options: DENY`, `nosniff`, `Referrer-Policy: no-referrer` (a site opened from a link in a message cannot tell where the visit came from), `Permissions-Policy`, COOP
    - CSP: `script-src 'self'` only. `style-src` needs `'unsafe-inline'` because Fluent UI injects styles at runtime and a static site cannot generate nonces. `connect-src` allows only self and Cognito. `img-src` allows `https:` so "Show images" works. The mail iframe (srcdoc) inherits this CSP and can only narrow it, **so #17 must add a meta CSP `img-src data: cid:` in the srcdoc itself**; otherwise tracking pixels load immediately. It also has `frame-src 'self'` and `frame-ancestors 'none'`
  - Web files: `cdk synth` uploads `web/dist` with two BucketDeployments
    - `assets/*` (hashed file names) get `immutable` for 1 year
    - Other files get `no-cache` and are uploaded second, followed by an invalidation of `/*`
    - Old files are not pruned, so tabs still running an old build can load their assets
    - The Lambda that does the copy is named `aws-serverless-mail-web-deploy`
    - `/config.json` (shipped with the `no-cache` set) contains `region`, `userPoolId` and `userPoolClientId`, which CDK fills in at deploy time. The app reads this file at startup, so one build works for every deployment. These values are not secret (every SRP request already contains them)
  - Domain: context `webDomain` + `webCertificateArn` (GitHub secrets) uses a wildcard cert in us-east-1, requested outside CDK (see [deployment](deployment.md)), with a minimum policy of `TLSv1.2_2025`. If unset, the `*.cloudfront.net` name is used

---

## 8. Data model (DynamoDB single-table)

A single table, `aws-serverless-mail-data` (on-demand, PITR, TTL attribute `expiresAt`, Streams with new + old images, deletion protection)

| Entity | PK | SK | Main data |
|---|---|---|---|
| Domain | `DOM#{domain}` | `#META` | status, type (`PRIMARY`/`ALIAS`), aliasOf, dkimTokens, mailFrom, limits, catchAll, sendingPaused |
| Domain registry | `DOMAINS` | `{domain}` | None (exists so all domains can be listed with one Query; written in the same transaction as `#META`) |
| User (directory entry) | `MBX#{domain}` | `{localpart}` | userId, email, cognitoSub (role/status are read from `SUB#` and quota/used from `#STATE`, so there is no duplicated data to keep in sync; a separate partition from `DOM#` so the API needs no write access to `DOM#`) |
| Alias (directory entry) | `ALS#{domain}` | `{localpart}` | email, targets (written in the same transaction as `ADDR#`; a separate partition from `DOM#` so the API needs no write access to `DOM#`) |
| Address lookup | `ADDR#{email}` | `#` | type (`USER`/`ALIAS`), userId or targets[], sendAs[], suspended (a copy of the user's status, written in the same transaction as `SUB#`) (ingest hot path: one GetItem per recipient) |
| Principal lookup | `SUB#{cognitoSub}` | `#` | userId, email, domain, role, status (`ACTIVE`/`SUSPENDED`); one read returns everything, for both the sign-in guard and `λ api` |
| User state | `USR#{userId}` | `#STATE` | email, modseq, usedBytes, quotaBytes, cognitoSub (written in the same transaction as `SUB#`, so one mailbox cannot have two logins) |
| Deleted mailbox | `DELETED` | `{userId}` | deletedAt, cognitoSub; the mailbox is closed, and its mail (and its sign-in, if Cognito failed) waits to be erased by `λ trash-purger` |
| Folder | `USR#{userId}` | `FLD#{folderId}` | name, role (inbox/sent/drafts/junk/trash/archive), uidValidity, uidNext, counts |
| Message | `USR#{userId}` | `MSG#{folderId}#{uid:010d}` | blobKey, threadId, internalDate, enteredAt (when it entered this folder), size, flags, from, to, subject, snippet, hasAttachments, modseq |
| Thread index | `MID#{userId}#{sha1(Message-ID)}` | `#` | threadId (computed from References/In-Reply-To) |
| Blob refcount | `BLOB#{s3Key}` | `#` | refs, size |
| Settings | `USR#{userId}` | `SET#{name}` | `SET#signature` and `SET#sender-name`: text, updatedAt (#18); `SET#vacation`; `SET#forwarding`: address, verified, code hash and expiry, stopped (why the platform turned it off), updatedAt; `SET#notifications`: hideSubject, onlyFrom, quiet hours (#28); later filters |
| App password | `USR#{userId}` | `APP#{id}` | name, argon2Hash, lastUsedAt |
| Contact | `USR#{userId}` | `CON#{id}` | name, emails (autocomplete) |
| Idempotency | `ING#{sesMessageId}` | `#` | TTL 7 days |
| Send key | `SNDK#{userId}` | `{idempotencyKey}` | id (outbound), messageId, state (pending / done), fingerprint (sha256 of the message), claimedAt (token that fences off stale holders), TTL 1 day (#18) |
| Sent through SES | `SNT#{outboundId}` | `#` | sesMessageId, userId, domain, recipients, kind, sentAt (the only data λ events trusts) |
| Domain event counts | `EVC#{domain}` | `{yyyy-mm-dd}` | sent, bounced, complained, TTL 32 days |
| Event seen | `EVT#{key}` | `#` | Prevents counting an event twice, TTL 15 days |
| Recovery address | `RCV#{userId}` | `#ADDRESS` | address, verified, the hash of the code that confirms it, its expiry and tries, version (changes with every new address and every reset, which voids the codes made for the one before). A partition of its own, so `λ recovery` needs no access to `USR#` |
| Push devices | `PUSH#{userId}` | `#DEVICES` | A map of at most 10 devices (#28): endpoint, p256dh, auth, name, addedAt, by a hash of the endpoint; and `resetAt`, the time of the last password or sign-in reset. A partition of its own, so `λ notifier` can write nothing else of the user's |
| Reset code | `RCV#{userId}` | `CODE#{hash}` | The hash covers the user, the address, its version and the code; TTL 1 hour |
| Recovery counts | `RCVA#{userId}` / `RCVP#{userId}` | `{yyyy-mm-dd}` | Codes sent today to confirm an address / to reset the password, TTL |
| Rate limit | `RL#{scope}#{yyyymmdd}` | `#` | counter, TTL 2 days |
| Audit log | `AUD#{domain}` | `{ts}#{ulid}` | actorId, actorEmail, action, target, detail (e.g. an alias's new targets), expiresAt (TTL 365 days; `ts` is fixed-width so entries sort by time; existing entries are never overwritten) |

**GSIs**
- `GSI1` (thread view): `GSI1PK = THR#{userId}#{threadId}`, `GSI1SK = internalDate`
- `GSI2` (delta sync): `GSI2PK = USR#{userId}`, `GSI2SK = MOD#{modseq:015d}` (sparse; includes tombstones of deleted messages, which have a 30-day TTL)

**Techniques**
- **Directory index** (#15): the admin API lists domains, and a domain's mailboxes and aliases, with Query (not Scan). Every entry is written in the same transaction as its main item (`CreateDomain`, `CreateUser`, `LinkPrincipal`, `PutAlias`); `CreateDomain` does not overwrite an existing domain (#47), and `PutAlias` does not overwrite an `ADDR#` that is a mailbox. Data written before the index existed is backfilled with `mailctl directory reindex` (a one-time scan that creates only missing entries, can be rerun, and moves old-style entries `DOM#{d}/ALS#{local}` and `DOM#{d}/USR#{local}` to `ALS#{d}` and `MBX#{d}`). Address and alias writes must pass a ConditionCheck that the domain exists and is not suspended. The local part must match the allow-list `[a-z0-9]` separated by single `.` `_` `+` `-` characters, at most 64 long.
- **UID/modseq allocation**: reads `#STATE` (modseq, usedBytes, quotaBytes) and `FLD#` (lastUid) with a consistent read, then writes the new values in the same `TransactWriteItems` as the message, conditioned on `modseq = :old` and `lastUid = :old`. On conflict it rereads and retries (optimistic concurrency). UIDs and modseqs therefore follow the actual commit order with no gaps. Mail that SQS redelivers is blocked by `DLV#{sesMessageId}` (TTL 15 days, longer than SQS's 14-day retention).
- **Delta sync**: GSI2 is eventually consistent and items can appear out of order, so the webmail (`useChangeSync`) queries from 50 modseqs before its position, every 30 seconds while the page is visible and when the window regains focus. Applying a change twice is harmless, because UIDs in a folder are never reused and `applyChanges` overwrites data only when the modseq is newer. The sync position is stored per QueryClient, so it survives a remount of the mail page. If it has not synced for more than 25 days, falls more than 5 pages (500 items) behind, or the server returns 400, it resets its position and reloads the whole list. Limitation: if an item appears in the GSI later than the next poll and more than 50 changes follow it, it can be missed until the page reloads.
- **Threading**: uses `MID#{userId}#{sha256(Message-ID)}` to find the thread of the latest known parent. If a reply arrives before its parent, it starts a new thread (an accepted limitation).
- **Trash/Junk auto-purge after 30 days** (#114, `internal/purge`): EventBridge runs `λ trash-purger` once a day (19:00 UTC). It goes through every mailbox and permanently deletes the messages that entered Trash or Junk more than 30 days ago, through the same transaction as a permanent delete in the webmail, so the folder counters, the quota, the `BLOB#` count and the sync tombstone stay right. DynamoDB TTL would skip all of these. The age counts from `enteredAt`, which every delivery and every move writes, never from the mail's own date. Mail stored before `enteredAt` existed goes only once a message that entered after it is old enough. UIDs follow the order in which messages entered, so the job reads each folder from its oldest message and stops at the first newer one. A message its owner restores meanwhile has another key and is left alone. A failed folder does not stop the others, and fails the run at its end, which raises an alarm. The raw object stays in S3 until the janitor removes it.
- **Erasing deleted mailboxes** (#183, `internal/purge`, [ADR-020](decisions.md#adr-020)): after Trash and Junk, the same run erases what each mailbox on the `DELETED` list left: the Cognito user, if the API could not delete it; the thread index, found with a scan of the keys because messages deleted earlier left entries that nothing lists; messages with their `BLOB#` count (one transaction each), folders, settings and tombstones; and last the entry in the list. It starts an hour after the deletion at the earliest, so that a request or a queued message that was under way has settled. A big mailbox takes several runs; each goes on where the last stopped.
- **Janitor** (#114, `internal/janitor`): EventBridge runs `λ janitor` once a week (Sunday 20:00 UTC). It removes stored mail that no mailbox uses any more: the raw message (`inbound/`, `outbound/`, `dsn/`, `drafts/`), its parsed form, its envelope and its `BLOB#` count.
  - It lists the bucket, then scans the table for the raw mail that messages name and for the counts. An object is deleted only if it is older than 30 days (a queue can hold a message for 14 days, and 14 more after one redrive) and both agree that nobody uses it. A scan is no snapshot, so whatever looks unused is checked in a second scan first. Sent mail that never had a count, such as an automatic reply to the outside, goes after 30 days too.
  - What it is not sure of stays and is logged by key: a count that disagrees with the messages, and received mail that never reached a mailbox (its ingest failed). A message that names no raw mail, or a table without any count, ends the run before anything is deleted; the error names the message, and every run fails until it is repaired.
  - A run that fails, or that runs out of time, raises an alarm; the next one goes on where it stopped.
  - Its role can scan only the keys, `blobKey` and `refs`, cannot read an object, and cannot delete old versions: what it deletes can be restored for 30 days (short-lived `TMP` copies for one day).
  - It reads the whole table. At 1 GB a run costs about 8 cents; a table of many gigabytes needs another design.
- **Import from another host** (#163, `internal/mailimport`, `mailctl import`, [guide](import.md)): an operator's command, with no resources of its own. It reads mbox and `.eml` files, and stores each message as ingest does (`inbound/{id}`, `parsed/{id}.json`, `Deliver`), oldest first, but offers none to automatic replies, forwarding or notifications.
  - The ID is `import-` + a hash of the mailbox, the message and how many other folders of the export have it too. It leaves out the folder itself, so a message that was moved between two exports is not imported twice. Mail programs' own header fields (`X-Mozilla-Status` and others), line endings and mbox quoting are taken out first, so every export of a message gives the same ID. Two mailboxes never share an imported object.
  - The `DLV#` marker of an imported message has no `expiresAt`, unlike that of received mail: the same export can be read again at any time, and what the user moved or deleted does not come back.
  - A folder that is not a system folder gets the ID `import-` + a hash of its name, and no role.
  - The export comes from someone else: it is read through `os.Root`, links are never followed, and the output has folder names and counts but no content.
- **Listing**: UIDs increase in arrival order, so a descending Query on SK returns newest to oldest directly.

### S3 layout (single bucket `aws-serverless-mail-store-{account}-{region}`)

```
inbound/{sesMessageId}            ← written by SES (raw MIME, source of truth)
outbound/{ulid}                   ← sent mail (raw MIME; the Sent copy and local copies point at it)
envelopes/{ulid}.json             ← its envelope, with Bcc (read by λ sender only)
outbound/TMP…, envelopes/TMP…, parsed/TMP…   ← forwarded copies and confirmation codes (lifecycle deletes after 30 days)
parsed/{blobId}.json              ← headers, text, sanitized HTML, attachment list (MIME part path)
dsn/{reportId}                    ← delivery report (DSN) delivered to the sender's Inbox (#20)
drafts/{ulid}                     ← draft in progress (MIME with Bcc); parsed copy at parsed/draft-{ulid}.json (#18)
tmp/uploads/{userId}/{ulid}       ← outgoing attachments (lifecycle deletes after 1 day; the browser PUTs directly via presigned URL; the bucket allows CORS only from the webmail origin)
tmp/attachments/{sha256(blobKey)[:32 hex]}/{part}   ← attachments extracted from raw on download (cached 1 day, #85)
```

- Attachments are **not extracted into separate copies** at ingest. They are extracted only on download and cached for 1 day, so storage is not doubled.
- Lifecycle: objects > 128 KB and older than 180 days → Glacier Instant Retrieval (files under 128 KB stay in Standard, because IA/GIR bill a 128 KB minimum)
- Versioning + noncurrent versions deleted after 30 days (recovers mail deleted by mistake)
- The bucket policy allows `ses.amazonaws.com` PutObject only when `aws:SourceAccount` and `aws:SourceArn` match, enforces TLS, and uses Block Public Access

---

## 9. API (REST, JSON)

Every endpoint is under `/api` (CloudFront → HTTP API → λ api)

| Group | Endpoints |
|---|---|
| Session | `GET /me` |
| Folders | `GET/POST /folders`, `PATCH/DELETE /folders/{id}` |
| Messages | `GET /folders/{id}/messages?cursor=&limit=`, `GET /messages/{folder}/{uid}`, `GET /messages/{folder}/{uid}/raw` → a presigned link valid for 5 minutes (downloads the `.eml`; not a redirect, because a fetch that carries a bearer token cannot follow a redirect to S3), `PATCH /messages/{folder}/{uid}` (flags, move), `POST /messages/bulk`, `DELETE /messages/{folder}/{uid}` |
| Attachments | `GET /messages/{folder}/{uid}/parts/{part}` → `{url, expiresIn}`, a presigned link valid for 5 minutes (#85) |
| Sync | `GET /api/changes?since={modseq}&cursor=&limit=` (#75) returns `data.messages` (current state) and `data.removed` (tombstones: folder, uid, modseq) ordered by modseq, with `meta.modseq`, plus `meta.nextCursor` if there is more to read. Without `since`, it returns only the current modseq as a starting point. The cursor is bound to the user and cannot be used by anyone else |
| Search | `GET /folders/{folder}/search?q=&cursor=&limit=` (#23) |
| Bulk | `POST /api/messages/{folder}/bulk` (#75) on the mailbox function accepts `{uids (1–50), action: flags (seen, flagged) / move (to) / delete}` and processes messages one at a time, like the single-message routes. It returns `done` (uid and the message's new state, if it still exists) and `failed` (uid and a code: `not_found`, `no_such_folder`, `busy`, `error`, or `not_done` when the Lambda is close to its timeout). The webmail sends batches of 50 in sequence |
| Compose | `POST /uploads`, `POST /drafts`, `DELETE /drafts/{uid}`, `POST /send` |
| Settings | `GET/PUT /settings/{signature,vacation,forwarding,filters}`, `PUT /settings/sender-name`, `GET/PUT /settings/notifications`, `POST /settings/notifications/devices`, `DELETE /settings/notifications/devices/{id}`, `GET/POST/DELETE /app-passwords` |
| Admin | `GET/POST /admin/domains`, `GET /admin/domains/{d}/dns`, `POST /admin/domains/{d}/verify`, `CRUD /admin/domains/{d}/users`, `CRUD /admin/domains/{d}/aliases`, `GET /admin/domains/{d}/stats` |

- **Response format**: success `{"data": …, "meta": {…}}`, error `{"error": {"code", "message"}}` (`unauthorized` 401, `forbidden` 403, `bad_request` 400, `not_found` 404, `unavailable` 503 without stating the cause; the cause goes to the log). Each refusal a person can act on has a code of its own (`address_taken`, `rights_changed`, `send_limit`, …), and the webmail words it in the reader's language (`web/src/i18n/errorWords.ts`); a test there fails when the API answers with a code that has no words. The API's own text is English and shows only as the detail of `bad_request`, `invalid_message`, `invalid_file` and `forbidden`, and of a code the app does not have. Every response has `Cache-Control: no-store`.
- **Principal**: trusts only the access token's `sub` (`token_use=access`; `client_id` and `iss` must match the web client and user pool, rechecked after the authorizer), then reads the principal from `SUB#` with the same rules as the sign-in guard (`auth.Authorize`). Successful lookups are cached for 60 seconds per instance and rejections for 10 seconds (to absorb repeated requests); table errors are not cached.
- **Admin (read, #15)**: `GET /admin/domains` (super admins see every domain; domain admins see only their own), `GET /admin/domains/{d}` (status + DNS table with each record's `state` and the time of the last check, `checkedAt` + BIND file, or `meta.dnsPending` if there are no DKIM tokens yet; `hosts` has the optional records of an active domain), `GET /admin/domains/{d}/users?cursor=&limit=` (the cursor is the local part), `GET /admin/domains/{d}/aliases`. Regular users get 403 before anything is read. A domain admin asking about another domain gets 404, the same as for a nonexistent domain, so they cannot learn which domains the system hosts. The cached principal serves only reads of the user's own mail. Every change, every `/admin` route and the reads that hand out an S3 link (`…/raw`, `…/parts/{part}`, whose link outlives the cache entry) reread the principal with a consistent read (`AuthorizeFresh`), so a suspension or role downgrade stops them immediately.
- **Admin (write, #15)**: `PUT /admin/domains/{d}/aliases/{local}` (`{"targets": [...]}`) and `DELETE …/aliases/{local}` (204). Domain admins can set targets only in their own domain; super admins can set them anywhere. An alias cannot overwrite a mailbox (409). `GET /admin/domains/{d}/audit?cursor=&limit=` returns the audit log newest first. The body must be `application/json` (415), a single JSON object of at most 16 KB (413), with no unknown fields (400). A suspended domain cannot be modified (404). Every write records `AUD#{domain}` (actor userId + email at the time, action, target, detail such as new targets, TTL 365 days) **in the same transaction as the change**, so no change goes unrecorded. Changes made through `mailctl` record the actor as `mailctl`. Such a change comes from a *system actor* (`store.SystemActor`: `mailctl`, the domain checker, the automatic pause), which the store trusts as far as its IAM role goes. Any other actor must carry the `sub` of its sign-in, and is refused without one; a test fails if code that serves requests makes a system actor (#78). Domain admins see actor names only for people in their own domain; changes by a super admin from another domain or by `mailctl` show as `byPlatform: true` without an identity. Domain admins see the targets of every alias, even in other domains, because they are responsible for where their domain's mail goes.
- **Admin (users, #15)**, served by `λ admin-users`: `POST /admin/domains/{d}/users` (`{"local", "role"?, "quotaBytes"?}`, 201) creates the mailbox, then the Cognito user, then links `SUB#`, and answers with the mailbox plus `temporaryPassword` (in this answer only; responses are `no-store`). If the Cognito step fails, the mailbox stays and the response is 502 `invite_failed`; call `POST …/users/{local}/invite` (`{"role"?}`) again; a Cognito user left by the first try gets a new temporary password and is signed out, but only after the link succeeds. `POST …/users/{local}/password-reset` (200 with `temporaryPassword`) and `POST …/users/{local}/totp-reset` (200) write the audit entry first, on condition that the caller is still an admin and the target's role is unchanged, then change Cognito and sign the user out; if Cognito fails, the response is 502 `reset_failed` and the reset should be repeated. Nobody can reset their own sign-in or a super admin's. `PATCH …/users/{local}` (`{"role"?, "status"?, "quotaBytes"?}`) changes role, status or quota in the same transaction as the audit entry, on condition that the role is still the value the admin saw when reading (otherwise 409). Suspension also marks the user's `ADDR#`, so nothing more is sent for them (queued mail, automatic replies, forwarding) while their mail still arrives, and calls `AdminUserGlobalSignOut`; if that fails, the response is 502 `signout_failed` and the request should be resent. Rules: the API grants only `USER` and `DOMAIN_ADMIN` (`SUPER_ADMIN` only through `mailctl`); only super admins can set quotas (0 = unlimited); mailboxes created by a domain admin get a 5 GiB quota; a domain admin can suspend or downgrade other domain admins in the domain; a super admin's mailbox can have only its quota changed, and only by a super admin; nobody can change their own role/status; role/status require an existing sign-in (409 `no_sign_in`). Audit: `user.create` (quota), `user.link` (role), `user.update` (what changed), `user.password_reset`, `user.totp_reset`. Every admin write (including aliases) has a ConditionCheck on the caller's `SUB#` in the same transaction, verifying that the caller is still ACTIVE and is a super admin or an admin of this domain (otherwise 403). There is therefore no gap between the permission check and the write, and when two admins downgrade each other at the same time, only one succeeds. The same check asks for a super admin when the write sets a quota or points an alias at another domain, and an admin's link never grants `SUPER_ADMIN` or touches a principal that has it. `mailctl` refuses to take the role from the last active super admin (it looks first and writes second, so do not lower two super admins at the same time). If the Cognito user has already been deleted, sign-out counts as successful. If the sign-in is linked to another mailbox, the response is 409 (the operator fixes it with `mailctl`).
  - `DELETE …/users/{local}?userId={id}` (204, #183, [ADR-020](decisions.md#adr-020)) deletes a mailbox for good. One transaction removes the address, the directory entry, the principal, `#STATE`, the recovery address and the devices, puts the user on the `DELETED` list and writes `user.delete` to the audit log; then the Cognito user goes, by its sub. If Cognito fails, the answer is still 204: that sign-in opens nothing any more, and `λ trash-purger` deletes it. The ID is required because the address is free at once: a repeated request must not delete a new mailbox that has it by then. A mailbox that is gone, or has another ID, is 404 `mailbox_gone`. Creating or inviting a mailbox never reuses the Cognito user of a deleted one: it is deleted first, with its authenticator. Refused: the caller's own mailbox and a super admin's (403), and a mailbox that the domain's catch-all or an alias of any domain still points at (409 `mailbox_in_use`; the text names them, except that a domain admin only learns that an alias on another domain exists). A session the user still has is refused on writes at once and on reads within the principal cache (60 seconds). Mail that was in the queue is routed again on its retry and bounces
- **Password recovery (#114)**, served by `λ recovery` (section 7). Without a sign-in: `POST /recovery/code` (`{"email"}`) always answers 202, and `POST /recovery/password` (`{"email", "code"}`) answers 200 with `temporaryPassword`, or 400 `wrong_code`; if Cognito fails after the code is used, 502 `recovery_failed`, and the user asks for a new code. With one: `GET`/`PUT`/`DELETE /settings/recovery` and `POST /settings/recovery/verify`, the same steps as forwarding. An address on a hosted domain is refused (400 `recovery_hosted`), because its owner may be locked out of it too.
- **Mail changes (#21)**, served by `λ mailbox` (its own role: reads the table, `PutItem`/`UpdateItem`/`DeleteItem` only on `USR#*` and `UpdateItem` only on `BLOB#*`; in S3 only `PutObject`/`DeleteObject` on `drafts/*` and `parsed/draft-*`):
  - `PATCH /messages/{folder}/{uid}` (`{seen?, flagged?}`) changes a message's flags
  - `POST /messages/{folder}/{uid}/move` (`{folder}`) moves a message to an existing folder, where it gets a new UID
  - `DELETE /messages/{folder}/{uid}` moves a message to `trash`, or deletes it permanently if it is already in `trash` (204)
  - `PUT /settings/signature` (`{text}`) saves the user's signature at `USR#{id}` / `SET#signature` (#18) as plain text: at most 1000 characters and 20 lines; no control characters (except tab and newline), no format characters (zero-width, bidi override), no line/paragraph separators or U+FFFD (which JSON produces from invalid UTF-8), and no lines starting with `>` (they would render as quotes). Trailing whitespace on lines and trailing blank lines are trimmed. Empty text deletes the signature. `GET /settings/signature` (`{text, updatedAt?}`) is served by `λ api` through the existing GET route. The compose page inserts the signature below a `-- ` line, above quoted or forwarded text
  - `PUT /settings/sender-name` (`{name}`) saves the name recipients see with the user's address, at `SET#sender-name`: at most 64 characters, no hidden characters (as in a signature) and no `=?`, which would read as an encoded word. Runs of spaces become one, and an empty name clears it. There is no `GET`: `GET /identities` returns the name with each address the user may send as, so the compose page, which waits for that list, puts it in `from.name`. Automatic replies carry it too; a forwarded copy keeps its original sender's name
  - `GET /settings/notifications` (#28) returns the rules (`hideSubject`, `onlyFrom`, `quiet: {from, to, zone}` or null), the `publicKey` to subscribe with, and the `devices` (id, name, addedAt; never the endpoint). `PUT` saves the rules. `POST …/devices` (`{endpoint, p256dh, auth, name}`) adds the browser: 201, 400 `push_not_supported` for an unknown push service, 409 `too_many_devices` above 10. `DELETE …/devices/{id}` (204) removes one, also if it is gone already. λ mailbox serves the `GET` too, since only it has the key
  - `POST /drafts` (same body as `POST /send` plus `replaces`, 201 `{uid, modseq}`) saves a draft to the `drafts` folder (#18) as a real message: MIME with Bcc kept at `drafts/{ulid}`, parsed at `parsed/draft-{ulid}.json`, and a message with the `\Draft` and `\Seen` flags. It counts toward quota like any other message (507 `mailbox_full` when full). A draft does not need recipients, a subject or a body yet, but everything else is checked as for sending, and From must be an address the user can send as (drafts can be saved for inactive domains). `replaces` is the UID of the previous draft: the new draft goes in and the old one comes out in one transaction (modseq advances by 2: the old draft's tombstone, then the new draft). Only messages with `\Draft` can be replaced (otherwise 404), and the old object is then deleted. A replacement writes `DRP#{old uid}` → new uid (TTL 1 day) in the same transaction, so a retried save, or a save from another tab with the old uid, follows through and replaces the latest draft instead of creating a duplicate. If the save definitely failed (quota, no draft, conflicts until retries run out), the object just written is deleted; if the error is ambiguous (timeout), it is kept, because the transaction may have committed. Drafts are not added to the thread index (no Message-ID is stored), and Bcc is read only from drafts (`mailparse.ParseDraft`); Bcc on incoming mail is not shown
  - `DELETE /messages/drafts/{uid}` on a draft deletes it permanently along with its object immediately (it skips trash, which would leave the Bcc in S3). Other messages in the drafts folder still move to trash as usual
  - `DELETE /drafts/{uid}` (204) permanently deletes a draft and its object after sending or when the user discards it; it applies only to messages with `\Draft`
  - The compose page autosaves the draft 2 seconds after the last edit and on close (it waits while a typed address is incomplete). Sending deletes the draft. The Discard button asks first, then deletes the draft. A draft is reopened from the Drafts folder with the Edit draft button (preserving From, Bcc, formatting and thread)
  - **Atomic:** every change increments the user's and the message's modseq, adjusts the folder counters (`total`, `unseen`, `sizeBytes`), and writes a tombstone `TMB#{modseq}` (GSI2, TTL 30 days) for delta sync, all in one `TransactWriteItems`, on condition that the modseq is still the value read. On a lost race it rereads and retries
  - **flags:** removing the last flag deletes the `flags` attribute entirely (a string set cannot be empty)
  - **Permanent delete:** decrements `usedBytes` and the `refs` of `BLOB#` but does not delete the S3 object, because several recipients share the same object. Deleting the object is the janitor's job (section 8)
  - **Security:** every key is built from the caller's userId, so other users' mail returns 404
  - **delta sync:** readers of GSI2 (`/api/changes`, #75) see changed messages and `TMB#` tombstones interleaved. A moved message therefore appears as two entries: a tombstone for (old folder, old UID) and a new item with the new UID. Clients offline for more than 30 days (the tombstone lifetime) must do a full resync
- **Attachment download (#85)**, served by `λ api` (webmail, 512 MB, 20-second timeout): `GET /messages/{folder}/{uid}/parts/{part}` serves only parts that the message's parsed data marks as attachments (otherwise 404), for messages in the user's own mailbox. On the first request it extracts the part from the raw message with `mailparse.ExtractParts` (the same rules as `Parse`, so the part numbers match) and stores a copy under `tmp/attachments/`; later requests use the copy. The link forces `Content-Disposition: attachment` (UTF-8 file name per RFC 6266 with an ASCII fallback name) (the name is encoded per RFC 5987 for every byte that is not an attr-char), and uses the real Content-Type only for PDF, PNG/JPEG/GIF/WebP, text/plain and CSV; everything else is `application/octet-stream`. Parts that are too large (40 MB) or too complex return 422 `cannot_extract` (retrying does not help; download the .eml instead). Messages whose raw is missing return 404. As a result, the browser never opens attached HTML or SVG on the bucket's domain.
- **Sending mail (#19)**, served by `λ submit`: `POST /send` (`{from: {name, address}, to, cc, bcc: [{name, address}], subject, text, html, inReplyTo, references}`, at most 3 MiB) responds 202 `{id, messageId}` once the message is queued; the sender then sends it and stores the Sent copy within a few seconds. Errors: 400 (names the invalid field, not the address), 403 cannot send as this address, 409 `domain_inactive`, 409 `in_progress`, 410 `attachment_gone`, 429 `send_limit`
  - **Attachments (#18):** `POST /uploads {filename, contentType, size}` (λ submit) checks the name (single line, no path, an extension SES does not block), the type (lowercase `type/subtype`) and the size (1 byte to 25 MB), then responds 201 `{id, url, headers, expiresAt}`: a presigned PUT to `tmp/uploads/{userId}/{ulid}` valid for 15 minutes, with the signature covering Content-Length and Content-Type. The browser PUTs the file directly to S3 (CSP `connect-src` allows the mail bucket host), then `POST /send` passes `attachments: [{uploadId, filename, contentType}]` and/or `forward: {folder, uid, parts}` (attachments of the forwarded message, by parsed part path). λ submit reads uploads from the user's own prefix and pulls parts from the original message's raw (`inbound/`, `outbound/`, `dsn/`), checks them again, allows at most 20 files and 25 MB in total (after base64 the whole message is still under 40 MB), then builds multipart/mixed, reading against a total budget (it stops as soon as 25 MB is exceeded and never loads everything into memory). Duplicate upload IDs in one message are rejected. `multipart/*` and `message/*` types are rejected at upload, and forwarded files of these types (attached messages) are forwarded as `application/octet-stream`. Every file is base64-encoded. Forwarded text files are converted to UTF-8 on read, so they declare `charset=utf-8`. `Parse` and `ExtractParts` use the same rules to decide which part is the body, so the part numbers the UI sees match the parts that can be fetched. Missing files (an expired upload, or a deleted original message; S3 returns AccessDenied instead of NoSuchKey because the role lacks ListBucket, so that also counts as missing) return 410 `attachment_gone`. Lifecycle deletes `tmp/`, including old versions, after 1 day. The idempotency key fingerprint covers upload IDs and parts, not file contents. λ submit uses 1024 MB and a 25-second timeout
  - **Attachments in drafts (#86):**
    - `POST /drafts` accepts `attachments` and `forward` the same way as `/send`, and `outbound.LoadFiles` (shared with submit) loads the files with the same 25 MB budget
    - `BuildDraft` keeps the files in the draft message along with Bcc
    - The response includes `attachments`, the list of the new draft's parts. Later saves and the final send reference these files with `forward: {folder: "drafts", uid, parts}`, so files are not uploaded again
    - Quota counts the full size of the draft
    - λ mailbox can read `tmp/uploads/`, `inbound/`, `outbound/` and `drafts/`, and uses 1024 MB and a 25-second timeout; λ submit can additionally read `drafts/`
    - Limitation: every autosave creates a whole new draft message, files included
  - The `Idempotency-Key` header (16–64 characters of `[A-Za-z0-9_-]`, optional; the webmail generates one UUID per message) makes resends safe (#18). The From permission is checked before the key is reserved; the first use of a key then reserves `SNDK#` with a new outbound ID and the message fingerprint. A key that is already queued returns the original receipt without sending again. A key that is still sending returns 409 `in_progress` (`Retry-After: 5`). A key reused for different message content returns 422 `key_reused`. If sending fails, the key is released, and a retry of the same message is queued with the same ID. A claim stuck for more than 1 minute (the λ died) is taken over by a retry with the same ID. Only the holder of the current token can finish or release it. The sender sends each ID once (`SNT#`), so there are no duplicate sends, but the quota may be counted twice in this case. The web client generates a new key when the message content changes after a failed send
- **Admin (domains, #15)**, served by `λ admin-domains`: `POST /admin/domains` (`{"name"}`, super admin, 201 with the DNS table; 409 if it already exists; 502 `identity_failed` if SES fails, with nothing saved), `POST /admin/domains/{d}/identity` (super admin, reruns SES setup without repeating completed steps), `POST /admin/domains/{d}/check` (checks the DNS records now, section 6; 502 `check_failed` if a lookup fails), `PATCH /admin/domains/{d}` (`{"status"?, "catchAll"?}`), and `DELETE /admin/domains/{d}` (super admin, an empty domain only, section 6; 204). Rules: only super admins can change status, and only to `ACTIVE` or `SUSPENDED`; only `ACTIVE` domains can be suspended; unsuspending returns a domain to `ACTIVE`; other statuses can become `ACTIVE` once SES has verified the domain (otherwise 409 `not_verified`). Domain admins can set the catch-all of their own domain (it must be an existing mailbox or alias in the domain; `""` = remove) but cannot modify suspended domains. Audit: `domain.create`, `domain.dns`, `domain.update`, `domain.delete`. Every write checks the caller within the transaction (creating domains and changing status require super admin).
- **IDOR**: a request can specify only a folder and a UID; DynamoDB keys are always built from the principal's `userId`, so other users' mailboxes cannot be referenced (404).
- **Pagination**: `cursor` is the UID of the last item on the previous page (`meta.nextCursor`); `limit` defaults to 50, maximum 100.
- Message content (`parsed/{id}.json`) is returned in the response if it is at most 4 MB. If it is larger, the response has `meta.bodyTooLarge`; if the file is missing, `meta.bodyMissing`. In both cases, download the raw instead. The `html` field comes from the sender, so the web client must render it in a sandboxed iframe (#17).

**Realtime**: Phase 1 uses delta sync every 30 seconds while the page is shown (requests are very small because only changes are returned), and Web Push while it is not (section 12); Phase 2 adds API Gateway WebSocket push.

---

## 10. Webmail (frontend)

- React + TypeScript + Vite, TanStack Query (cache + delta sync), TanStack Virtual (smooth scrolling through tens of thousands of messages)
- 3-pane layout like Roundcube, collapsing to 1 pane on mobile; dark mode, keyboard shortcuts, Thai/English i18n
- The UI uses Fluent UI 2 (`@fluentui/react-components`) under the app's own theme and component recipes ([design system](design-system.md)), with a three-part layout: a white top bar that holds the search, a collapsible navy folder rail with the button that starts a message, the message list as a column and the open message as a card beside it. It uses no one else's product name, logo or icons.
- Auth uses Amplify v6 (SRP only), reads the pool settings from `/config.json` at app startup, and sends the access token (not the ID token) to `/api/*`. The React Query cache is recreated every session, and any 401 from the API returns the user to the sign-in page.
  - Tokens are stored in `localStorage`, Amplify's default (a deliberate choice: opening a new tab does not require signing in again). The risk is that XSS could steal the refresh token, so this is mitigated with CSP `script-src 'self'`, a 15-minute access token, a 7-day refresh token, and token revocation enabled, so `signOut()` also revokes the refresh token in Cognito.
  - `/raw` download links must be `https://*.amazonaws.com` before the app navigates to them.
  - Forgotten password (#114): "Forgot your password?" asks for the address, then for the code, signs in with the temporary password at once, and goes on to the same new password and TOTP steps. The temporary password stays in memory until it is replaced, so that a sign-in that fails can be tried again with the same code. `/config.json` says whether the platform has recovery; without it the page only says to ask the admin. The recovery address is set from Settings → Sign-in and security, with the card it shares with Forwarding (`ConfirmedAddressCard`)
  - TOTP: set up from Settings → Sign-in and security, and from the `CONTINUE_SIGN_IN_WITH_TOTP_SETUP` step at sign-in, using `setUpTOTP` → `verifyTOTPSetup` → `updateMFAPreference({ totp: 'PREFERRED' })`. The QR code is drawn in the browser as an SVG data URL (the secret is never sent to an external service). Since #49 the pool requires MFA for everyone, so setup during sign-in is the main path.
- **Settings**: one page at `/settings/{section}`, reached from the gear in the top bar or the account menu: Name and signature, Automatic reply, Forwarding, Notifications, Sign-in and security, and Language and appearance. A menu beside the section names them with what each is set to; on a narrow screen it is a page of its own at `/settings`. A change is kept until it is saved, and leaving with one asks first.
- **Admin (#22)**: users with `SUPER_ADMIN` or `DOMAIN_ADMIN` see Mail / Admin links in the top bar. `/admin` lists domains, and `/admin/domains/{d}[/users|/aliases|/dns|/settings|/audit]` shows these tabs: Overview (status, what is left to do, and the way to the other tabs), DNS records (what is left to do with "Check now", the records in two steps with their state, copy each value, copy or download the BIND file `{d}.zone`), Mailboxes (create, showing the temporary password once with a message to copy; create a missing sign-in; reset a password or authenticator app; edit role/status/quota sending only changed values; delete for good after accepting the loss and typing the whole address; edit, reset and delete sit in one menu on the row), Aliases (add, edit targets one per line, delete after confirmation), Settings (catch-all, alias of another domain, suspend, delete the domain), and Audit log (50 entries at a time). Mailbox edit buttons follow the API rules: role/status are editable when a sign-in exists, the mailbox is not a super admin's, and it is not the user's own; quota is editable only by super admins. No role can edit mailboxes and aliases of a suspended domain (the store rejects it). Expected 5xx responses (`invite_failed`, `signout_failed`, `reset_failed`, `identity_failed`, `ses_unavailable`, `check_failed`) show a message describing the next step instead of a generic one. Buttons are shown by role only; for example, add domain, change status and reset SES identity are visible only to super admins, and domain admins cannot edit suspended domains. **The API performs the real authorization check every time**; the UI only hides buttons that cannot be used. A regular user who opens an `/admin` link gets the mail page instead. 4xx error messages from the API are shown as the API wrote them, and a 401 from a write (mutation) also returns to the sign-in page, as it does for reads.
- **Composing mail (#18, first part):**
  - The New message button and Reply / Reply all / Forward in the reading pane open a panel on the right (`OverlayDrawer`) that sends plain text from the user's own address through `POST /api/send`
  - Dark mode (#23): account menu or Settings → Appearance offers Match system / Light / Dark, stored in localStorage (`aws-serverless-mail.colorScheme`). The default follows the system and tracks it live (`prefers-color-scheme`). Message content still renders on a white background (`color-scheme: light` in the iframe) so colors chosen by the sender stay readable; everything else uses Fluent tokens
  - Thai/English (#23): a typed dictionary in `web/src/i18n/messages.ts` (`th` must contain every key of `en`, or the build fails), with no extra library. The language is chosen from the account menu or Settings, stored in localStorage (`aws-serverless-mail.language`), and defaults to the browser language. `<html lang>` is set to match. Dates use the language's locale (Thai uses `th-TH` with Buddhist Era years). System folder names are translated by role; user-created folders keep their names. API error messages remain in English. Done: shell, mail page, reading, search, send status, shortcuts, signature, security, compose (including error messages and upload status), sign-in page. The quote attribution line in replies ("On … wrote:") and the forward header are written into the message in the author's language (as Gmail does); "Re:"/"Fwd:" in the subject stay standard. Remaining: admin
  - Mail page shortcuts (#23): `/` searches the folder, `c` composes a new message, `g` then `i`/`s`/`d` goes to Inbox/Sent/Drafts, `x` (or Space, always) selects the message in focus, `?` shows the list. Each row of the list is one tab stop, its link; the box is left out of the tab order. They do not fire while typing in a field, in the editor, in menus or lists that handle keys themselves, while a dialog, drawer or menu is open, on key repeat, or with Ctrl/Alt/Cmd/Shift (except `?`). Shortcuts can be turned off from Settings → Language and appearance (WCAG 2.1.4, stored in localStorage `aws-serverless-mail.shortcuts`)
  - Reply goes to Reply-To if present (otherwise From), quotes the original with `> `, and sets `In-Reply-To` and `References` (at most 50), so the thread continues
  - Reply all removes the user's own address and duplicates, and does not stack `Re:`. Forward includes the original headers in the body (attachments are not forwarded yet)
  - The recipient field accepts `,`, `;` and newlines as separators, as well as the `Name <address>` form. Addresses and the recipient count (at most 50) are checked before calling the API, and API error messages (e.g. 429 `send_limit`) appear in the panel without discarding what was written
  - Closing or Discard with unsaved edits asks before discarding. A successful send shows a toast and refreshes the Sent folder immediately and again after 3 seconds (the sender stores the copy asynchronously)
- **Mail management (#21):**
  - Opening an unread message marks it as read automatically (once per message)
  - The reading pane has Mark read/unread, Flag/Unflag, Move to (a menu of other folders), and Delete, which moves to Trash; in Trash it becomes Delete forever, which asks first
  - Results update the list and reading pane cache immediately, then refresh the per-folder counts. Moved or deleted messages leave the list and the reading pane closes
  - The message list shows a flag icon on flagged messages
- Editor (second part): TipTap (rich text) + plain text, signatures, identities (send as an alias), attachments, drafts
- **HTML email rendering security** (the top risk for any webmail):
  - Server-side sanitization at ingest (bluemonday) and a second client-side pass (DOMPurify)
  - Mail laid out wider than a phone is held to its width by the reading pane's own style (below 600 px); what still cannot fit scrolls inside the message, never the page
  - The srcdoc always puts its own meta CSP before the message content (`default-src 'none'; img-src data: cid:`, plus `https:` when the user shows images, or only the mail bucket's origin when the message has images of its own). DOMPurify strips `meta`, `base`, `link` and forms. Every link opens in a new tab with `noopener noreferrer`
  - The iframe uses `sandbox="allow-popups allow-popups-to-escape-sandbox"` (no `allow-scripts` and no `allow-same-origin`)
  - Rendered in an `<iframe sandbox srcdoc>` without `allow-scripts` + a strict CSP
  - External images are blocked by default (to stop tracking pixels), with a "Show images" button
  - Images inside the message (`cid:`) always show, because loading them tells the sender nothing. The webmail asks for a presigned link to each one, 2 at a time and at most 20, and puts the links in the srcdoc. An inline image is listed as a file instead if its type is not served as an image (such as SVG), the HTML does not refer to it, it is past the limit, or its link fails
  - Attachments download with `Content-Disposition: attachment` from a presigned URL
- The admin panel lives in the same SPA, with menus shown by role

---

## 11. Protocol gateway (Phase 2)

Lets standard mail apps work, reading and writing the same data as the webmail.

- **Go**: `emersion/go-imap` v2 (server), `emersion/go-smtp`, `emersion/go-message` (check go-imap v2's readiness before starting, because v2 has been in beta for a long time)
- Supports IMAP4rev1 + IDLE + MOVE + UIDPLUS (CONDSTORE later), SMTP submission 465 (implicit TLS) / 587 (STARTTLS)
- **Stateless**: all data lives in DynamoDB/S3, so it can run on **Spot**. ASG min = max = 1 (t4g.nano/micro/small, capacity-optimized). At boot, user-data attaches the Elastic IP to the new instance. If Spot reclaims the instance, clients reconnect on their own within a few seconds
- **TLS**: Let's Encrypt via certmagic + DNS-01 challenge with Cloudflare (ACM cannot export certs to EC2 for free). The cert is a wildcard so host names do not appear in CT logs ([ADR-013](decisions.md#adr-013))
- **IDLE notification**: ingest publishes to SNS `mailbox-events` → the gateway's SQS queue (long polling)
- **No port 25 unblock and no PTR record needed**, because the gateway never sends mail directly to other MTAs; all outbound mail goes through SQS outbound → SES
- The security group opens only 993/465/587; no SSH (SSM Session Manager instead), IMDSv2, login rate limiting per IP/account
- Runs in a public subnet + VPC gateway endpoints for S3/DynamoDB (free); **no NAT Gateway**
- Client autoconfig: a downloadable `.mobileconfig` (iOS/macOS) on the settings page + SRV records (RFC 6186)

---

## 12. New-mail notifications

Notifies on new mail **without sitting on the mail receiving path**. Web Push is live (#28, `internal/notify`, `internal/webpush`, stack `MailNotifications`, [ADR-019](decisions.md#adr-019)); the other channels come later.

| Channel | Notifies when | Cost | Phase |
|---|---|---|---|
| **Web Push** (PWA + service worker, VAPID) | Even after the tab/browser is closed, on desktop and Android; on iPhone/iPad (iOS 16.4+) when installed via "Add to Home Screen" | Free (sent directly to the browser's push service) | Done (#28) |
| In-app realtime (WebSocket) | Webmail is open | ≈ $0 | 2 |
| IMAP IDLE | Desktop and Android mail apps | Included in the gateway | 2 |
| Webhook: Telegram / Slack / Discord / LINE Messaging API | Inside that app | Free (LINE Official Account has a limited free message quota; LINE Notify has been discontinued) | 3 |

**From a delivery to a device**
1. After a message is stored in an Inbox, λ ingest (mail from outside) or λ sender (mail from another user here) puts an event on the SQS queue `aws-serverless-mail-notices`. It holds only `{userId, folder, uid}`. If that fails, it is logged and the mail goes on: nothing waits for a notification or is tried again for it. Junk, suspended users and imported mail cause no event.
2. λ notifier reads the user's devices and settings, then the message. It stays quiet if there is no device, during quiet hours, for a sender that is not on the user's list, or if the message was read, moved or deleted meanwhile.
3. It sends `{uid, from, subject}` to each device, or only `{uid}` if the user hides them. The push service cannot read it (RFC 8291).
4. The service worker (`web/public/sw.js`) shows one notification for all the mail since the app was last looked at, with a count. The app clears it whenever it is shown. Choosing it opens the message, or the Inbox if there are several. In an app that is already open it changes the page without loading it again, so a message being written stays.

**Devices and settings**
- Settings → Notifications. Turning a device on asks the browser for permission, so it happens on each device. On an iPhone or iPad outside the Home Screen, the page shows how to install the app instead.
- A user has at most 10 devices, in one item `PUSH#{userId}`. Signing out removes the device and ends the browser's subscription, as does another user signing in there. A session that only expires keeps it, so notifications go on.
- Resetting a password or sign-in (by an admin or through recovery) forgets every device, in the same transaction. An access token from before the reset works for up to 15 minutes more, so the item also keeps the time of the reset (`resetAt`), and only a session that signed in later (`auth_time`) can add a device.
- Settings (`SET#notifications`): hide the sender and the subject, only from certain addresses or domains (at most 50), and quiet hours in the time zone of the browser that set them. They apply to all the user's devices.

**Sending**
- The endpoint comes from the browser, so the API and the notifier accept only the hosts of known push services (Google, Mozilla, Apple, Microsoft), over HTTPS and without redirects. Otherwise anyone could make the platform send requests to any address.
- 404 or 410 from the push service removes the device. A refusal (400, 401, 403) is logged and removes nothing, since the fault may be ours. The event is tried again only if no device got it and a push service was unavailable, so nobody is notified twice.
- Events live an hour on the queue: after that the notification is of no use. Push services keep a message for a device that is off for a day, and only the newest one (`Topic`).
- The VAPID private key is in SSM Parameter Store (SecureString). A custom resource (`cmd/push-key`) makes it on the first deploy and never replaces it, because browsers are bound to the key they subscribed with. The stack and the API see only the public half.
- λ notifier reads the table and may change only the `devices` of `PUSH#*`. It has no access to S3.

iOS Mail does not support instant push with generic IMAP (it polls on a schedule), so iPhone users should use Web Push through the PWA.

---

## 13. Search

| Phase | Approach | Pros / cons |
|---|---|---|
| 1 (done, #23) | Query `USR#{id}` / `MSG#{folder}#` newest first + `contains(searchText, :term)` for every term (AND) on `searchText` (lowercase, at most 2 KB: subject, From/To/Cc names and addresses, and the start of the body, written at delivery). Reads 200 messages per round, at most 10 rounds per request, stops once `limit` results are found, and returns `nextCursor` (UID) to continue. A page can come back empty while older messages remain, so the web app has a "Search older messages" button. Queries are 2–100 characters, at most 5 terms | No fixed cost; Thai substring search works; suitable for mailboxes of tens of thousands of messages |
| 3 | **Per-user SQLite FTS5 index (`trigram` tokenizer) stored on S3**, written through SQS FIFO (`MessageGroupId = userId`, so there is one writer per user). λ search caches the file in `/tmp` | Full-text search over the body; Thai search works (trigram needs no word segmentation); near-zero cost |

OpenSearch Serverless is not used because its minimum cost is hundreds of dollars per month ([ADR-009](decisions.md#adr-009))

---

## 14. Security checklist

- [ ] A separate least-privilege IAM role per Lambda (CDK grant)
- [ ] Every handler checks `principal.domain` against the resource + integration tests for cross-tenant IDOR
- [ ] S3: Block Public Access, SSE-S3, enforce TLS, SES PutObject conditioned on SourceAccount/SourceArn
- [x] CloudFront OAC, HSTS, CSP, `X-Content-Type-Options`, `Referrer-Policy` (stack `MailWeb`)
- [ ] Two-layer HTML sanitization + sandboxed iframe + external image blocking
- [ ] Outbound guardrails (From permission, quota, automatic pause on high bounce/complaint rates)
- [ ] MFA for admins, app passwords for IMAP/SMTP
- [x] GitHub Actions → AWS through OIDC (no access keys), read-only diff role for PRs
- [ ] Host names that do not reveal their purpose + wildcard certificate + no SRV/autoconfig ([ADR-013](decisions.md#adr-013))
- [ ] Audit log of admin actions + CloudTrail (the trail: `MailAudit`, deployed by hand; its changes are denied to every project role)
- [ ] Secrets only in SSM Parameter Store, never in the repo

---

## 15. Observability & cost guardrails

- Structured JSON logs with `requestId`, `domain`, `userId` (mail content is never logged), 14-day retention (`goFunction`)
- Metrics (EMF, #25): `internal/metrics` writes log events in Embedded Metric Format to CloudWatch Logs, and CloudWatch turns them into metrics (no API calls, no extra permissions). Namespace `aws-serverless-mail`, with a single dimension, `Service`
  - `Ingest`: `MessagesStored`, `MailboxDeliveries`, `MailboxesFull`, `MessagesUnrouted`, `MessagesDropped`, `Bounces`, `ProbesReceived`
  - `Submit`: `MessagesQueued`, `Recipients`, `AttachmentBytes`
  - `Sender`: `MessagesSent`, `LocalCopies`, `Undeliverable`, `SESRejected`, `GaveUp`
- Dashboard `aws-serverless-mail` (stack `MailObservability`, which references resource names from `names.ts`; the API ID is read from SSM `/mail/aws-serverless-mail/http-api-id` (SSM reserves names that start with aws), written by MailApi, instead of a stack export, so the API can still be replaced): mail flow from EMF, SES reputation, oldest message age for every queue, DLQ depth, webmail API (count/4xx/5xx/p95), Lambda errors and p95 duration for every function, account-wide concurrency and throttles
- Alarms → SNS email:
  - DLQ > 0 on every queue, outbound queue backlog of 15 minutes, API 5xx, sign-in guard
  - Lambda errors (crash/timeout ≥ 3 in 5 minutes) on every core function: api, admin-users, admin-domains, recovery, mailbox, submit, ingest, sender, events
  - λ notifier errors. Its DLQ alarm means missed notifications, not missed mail; that DLQ empties itself after a day
  - Failed rounds of the two 5-minute checks, `λ domain-checker` and `λ domain-hosts` (≥ 2 in 15 minutes), and of the daily and weekly cleanups (any)
  - Any error in the log of `λ recovery`: a reset code that could not be sent answers like one that was
  - Any Lambda throttle in the account ≥ 1 (shared concurrency quota, #3)
  - SES bounce rate ≥ 4% / complaint rate ≥ 0.08% for the configuration set (below the 5% / 0.1% at which SES starts a review; mail volume is still low, so 2% / 0.05% thresholds would fire on a single bounce)
- Deliverability: tested manually per `docs/deployment.md` (mail-tester.com and headers in Gmail)
- AWS Budgets alerts at $10 and $25 + Cost Anomaly Detection; every resource is tagged `Project=aws-serverless-mail`

---

## 16. Repository layout

```
aws-serverless-mail/
├── infra/                 # AWS CDK (TypeScript), split into stacks: data, mail-edge, api, web, gateway, observability
├── backend/               # A single Go module shared by the Lambdas and the gateway
│   ├── cmd/
│   │   ├── api/           # λ REST API (webmail + admin)
│   │   ├── ingest/        # λ inbound pipeline
│   │   ├── sender/        # λ outbound
│   │   ├── events/        # λ SES delivery events
│   │   ├── domains/       # λ Step Functions steps
│   │   ├── mail-prober/   # λ hourly message that checks mail still arrives
│   │   ├── trash-purger/  # λ daily delete of old Trash and Junk mail
│   │   ├── recovery/      # λ password recovery: the only public API routes
│   │   ├── janitor/       # λ weekly cleanup of stored mail that no mailbox uses
│   │   ├── domain-hosts/  # λ each domain's own web names and their certificates
│   │   ├── notifier/      # λ new-mail notifications (Web Push)
│   │   ├── push-key/      # λ custom resource that makes the Web Push key once
│   │   └── gateway/       # IMAP + SMTP submission (EC2)
│   └── internal/
│       ├── dnsrecords/    # Per-domain DNS records + BIND export (done)
│       ├── store/         # repository: DynamoDB + S3
│       ├── mailparse/     # parse, sanitize, snippet, charset (TIS-620) (done)
│       ├── routing/       # address resolution, aliases, filters, auto-reply
│       ├── auth/          # principal, roles, app passwords
│       └── dnscheck/      # DoH checker + Cloudflare client
├── web/                   # React + Vite (webmail + admin)
├── docs/                  # This document + ADRs + diagrams
└── .github/workflows/     # lint, test, cdk diff (PR), deploy (main)
```

---

## 17. Testing strategy

| Level | Tools | Coverage |
|---|---|---|
| Unit | Go `testing` (table-driven), Vitest | MIME parse/build, charset, routing, filters, sanitize, UID/modseq logic |
| Integration | DynamoDB Local + MinIO (or LocalStack) in CI | repository, ingest end-to-end from `.eml` fixtures, tenant isolation |
| E2E | Playwright | login, read, compose and send, attachments, admin adds domain/user |
| Mail flow smoke | Scripts in staging | Real sends through SES to test mailboxes, checking they reach the inbox; mail-tester.com score |
| IMAP compliance (Phase 2) | imaptest / Thunderbird / iOS | Core commands, IDLE, MOVE |

Coverage target ≥ 80% for `backend/internal`, plus a range of real `.eml` fixtures (Thai, multipart, inline image, calendar invite)

---

## 18. Known limitations

| Limitation | Impact | Mitigation |
|---|---|---|
| SES cannot reject nonexistent recipients during SMTP | The sender gets 250 OK first | `SendBounce` only when SPF/DMARC pass |
| Forwarding to external addresses requires rewriting From | Recipients see "via" | Set Reply-To to the original sender; explain it on the settings page |
| Only one active receipt rule set per region per account | Sharing the account with other workloads is awkward | Use a dedicated AWS account for this project |
| All tenants share SES reputation | One tenant can hurt the whole system | Guardrails (section 5) + automatic pause |
| Maximum message size 40 MB (SES) | Large files cannot be sent | 25 MB limit in the UI; suggest sharing a link |
| No IMAP in Phase 1 | Web access only | Phase 2 gateway |
