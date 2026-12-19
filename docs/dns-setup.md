# DNS setup (Cloudflare)

The system has 2 types of domain.

| Type | Example | Purpose |
|---|---|---|
| **Platform domain** (set up once) | `example.net` | Address of the webmail/admin (`<web-host>.example.net`) and the gateway (`<gateway-host>.example.net`) |
| **Mail domain** (each company/domain added) | `company-a.com` | User email addresses, e.g. `alice@company-a.com` |

Users on every domain open webmail at `https://<web-host>.example.net` and log in with their full email address (the same model as Mailu, which has one hostname but supports many domains). A domain can also have [its own address](#optional-its-own-address-and-tls-only-delivery), `https://mail.company-a.com`, which leads there.

> `<web-host>`, `<gateway-host>` and the MAIL FROM label (default `bounce`) are set to words that do not reveal a mail system, to reduce scanning. See [ADR-013](decisions.md#adr-013)

> **Cloudflare rule**: every record in this document must be **DNS only (gray cloud)**. A proxied DKIM CNAME fails verification.
> Also, if the domain has ever used **Cloudflare Email Routing**, disable it first, because Email Routing takes over the MX records.

---

## 1. Mail domain: records to set per domain

The system shows the real values (DKIM tokens) on the admin page after you add the domain, along with a BIND zone file you can import right away. The page also shows what was found of each record. It is checked every 5 minutes, or at once with "Check now".

**Publish record 1 (MX) last.** The domain becomes active by itself once records 2–8 are in place. Mail that arrives before that is returned to its sender, so the zone file leaves the MX record out until the domain is active.

| # | Type | Name | Content | Purpose |
|---|---|---|---|---|
| 1 | MX | `@` | `inbound-smtp.ap-southeast-1.amazonaws.com` (priority 10) | Receives inbound mail through SES |
| 2 | TXT | `@` | `v=spf1 include:amazonses.com ~all` | SPF for the main domain |
| 3 | CNAME | `{token1}._domainkey` | `{token1}.dkim.amazonses.com` | Easy DKIM (verifies the domain + signs mail) |
| 4 | CNAME | `{token2}._domainkey` | `{token2}.dkim.amazonses.com` | 〃 |
| 5 | CNAME | `{token3}._domainkey` | `{token3}.dkim.amazonses.com` | 〃 |
| 6 | MX | `bounce` | `feedback-smtp.ap-southeast-1.amazonses.com` (priority 10) | Custom MAIL FROM (SPF alignment) |
| 7 | TXT | `bounce` | `v=spf1 include:amazonses.com ~all` | SPF for MAIL FROM |
| 8 | TXT | `_dmarc` | `v=DMARC1; p=none; rua=mailto:dmarc@company-a.com; adkim=s` | DMARC (start at `p=none` → `quarantine` once reports are clean) |

**Why all 8 records are required**
- Gmail/Yahoo/Outlook require senders to pass aligned SPF + DKIM + DMARC. Records #3–5 align DKIM with `company-a.com`, and #6–7 align SPF through `bounce.company-a.com`
- If other services also send mail on behalf of the domain (for example, a marketing system), merge SPF into a single record, e.g. `v=spf1 include:amazonses.com include:other.example ~all`
- Once you are sure every system sends through SES, change `~all` to `-all`

### Moving a domain that has mail in use

1. Add the domain and publish records 2–8. Leave its MX records as they are. If it has an SPF record, add `include:amazonses.com` to that one; two SPF records make both invalid. If it has a DMARC record, keep it and do not add record 8.
2. Create a mailbox or an alias for every address in use.
3. Wait until the domain is active. It can now send mail; incoming mail still goes to the old service.
4. Replace all of its MX records with record 1.
5. Keep the old service for a few days: some senders use the old MX record until it expires from their cache. Mail already stored there is not moved.

A BIND import adds records and replaces none, so for such a domain add the SPF and DMARC records by hand.

### Optional: its own address, and TLS-only delivery

An active domain can have four more records. The admin page shows them with their values and state, below the required ones. They are checked every 5 minutes; nothing depends on them.

| Step | Type | Name | Content | Purpose |
|---|---|---|---|---|
| A | CNAME | `mail` | `dxxxxxxxxxxxx.cloudfront.net` | `https://mail.company-a.com` leads to the webmail |
| A | CNAME | `mta-sts` | `dxxxxxxxxxxxx.cloudfront.net` | Serves the MTA-STS policy of the domain |
| B | TXT | `_mta-sts` | `v=STSv1; id=…` | Tells other mail servers to read that policy ([RFC 8461](https://www.rfc-editor.org/rfc/rfc8461)) |
| B | TXT | `_smtp._tls` | `v=TLSRPTv1; rua=mailto:dmarc@company-a.com` | Asks them to report failures ([RFC 8460](https://www.rfc-editor.org/rfc/rfc8460)) |

1. Publish the records of step A, as **DNS only**. The platform sees them within 5 minutes and has CloudFront issue a certificate for them, usually within minutes. If the domain has a CAA record, it must allow `amazon.com`. A browser that has opened `mail` keeps to HTTPS for that name for 30 days.
2. Wait until the page says **Working**, then publish the records of step B. `mta-sts` is served only while the platform's MX record is the domain's only one, because the policy turns every other server away.
3. Give `dmarc@company-a.com` a mailbox or an alias, since the reports go there.

Either name works without the other. The `mail` record is left out for the domain the webmail itself is at. If `mail.company-a.com` is a mail domain of its own, leave the `mail` record out too, because a name with MX or TXT records can have no CNAME.

**Before the mail of the domain moves to another service**, remove `_mta-sts` and wait a day. Servers that have read the policy keep it that long, and refuse to deliver anywhere else until then. Only then change the MX record. To stop using the names, remove their records: the platform gives a name up once it has been gone for an hour, so that one wrong answer from DNS takes no domain down.

### Optional: mail apps (Phase 2)

| Type | Name | Content | Purpose |
|---|---|---|---|
| SRV | `_imaps._tcp` | `0 1 993 <gateway-host>.example.net` | Lets mail apps discover the IMAP server automatically (RFC 6186) |
| SRV | `_submissions._tcp` | `0 1 465 <gateway-host>.example.net` | SMTP submission (implicit TLS) |
| SRV | `_submission._tcp` | `0 1 587 <gateway-host>.example.net` | SMTP submission (STARTTLS) |

SRV records make mail app setup easier, but they reveal the gateway name. If you want to hide the name ([ADR-013](decisions.md#adr-013)), skip them.

---

## 2. Platform domain: set up once

| Type | Name | Content | Purpose |
|---|---|---|---|
| CNAME | `<web-host>` | `dxxxxxxxxxxxx.cloudfront.net` | webmail + admin + API |
| CNAME | `_xxxxxxxx` | `_yyyyyyyy.acm-validations.aws` | validates the ACM wildcard certificate `*.example.net` |
| A | `<gateway-host>` | Elastic IP of the gateway (IMAP + SMTP submission) | Phase 2 |
| AAAA | `<gateway-host>` | IPv6 address of the gateway (free) | Phase 2 (optional) |

If the platform domain also sends and receives mail, add all 8 records from section 1 as well.

---

## 3. Auto-setup with the Cloudflare API (optional)

1. Cloudflare Dashboard → My Profile → API Tokens → Create Token
2. Permission: **Zone → DNS → Edit**, Zone Resources: **only that domain's zone**
3. Paste the token on the admin page → the system calls the Cloudflare API to create every record with `proxied: false`
4. The system stores the token in SSM Parameter Store (SecureString) only as long as needed; you can delete it once setup is done

---

## 4. Verify manually

```bash
dig +short MX company-a.com
dig +short TXT company-a.com
dig +short TXT _dmarc.company-a.com
dig +short MX bounce.company-a.com
dig +short CNAME {token1}._domainkey.company-a.com
```

With the optional records:

```bash
curl -sI https://mail.company-a.com | grep -i '^location'
curl -s https://mta-sts.company-a.com/.well-known/mta-sts.txt
dig +short TXT _mta-sts.company-a.com
```

Then send a test email to mail-tester.com (target 10/10) and open "Show original" in Gmail. You must see `SPF: PASS`, `DKIM: PASS`, `DMARC: PASS`.
