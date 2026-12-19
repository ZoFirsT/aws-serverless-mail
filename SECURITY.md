# Security policy

## Reporting a vulnerability

Please **do not open a public issue** for a security problem.

Report it privately through GitHub: on this repository, open **Security → Report a vulnerability** ([private vulnerability reporting](https://github.com/ZoFirsT/aws-serverless-mail/security/advisories/new)). Include what you found, how to reproduce it, and the impact you expect.

You should get a first answer within 7 days. Fixes are made on `main`; there are no maintained release branches.

## Scope

In scope: the code in this repository, which covers the Go Lambdas, the CDK app, the webmail and the GitHub Actions workflows. Tenant isolation, authentication, the handling of untrusted mail (MIME, HTML) and IAM are the areas that matter most.

Out of scope:
- Findings that need a deployment's own AWS credentials.
- AWS or GitHub services themselves; report those to the vendor.
- The maintainer's live deployment. Do not test against it.

## Design notes

`docs/architecture.md` (security section) and `docs/decisions.md` describe the threat model and its limits, for example ADR-013 (what never goes into the repository), ADR-014 (human access) and ADR-016 (limits on the CDK deploy role).
