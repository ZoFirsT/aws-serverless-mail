# aws-serverless-mail: notes for Claude

Multi-domain, serverless mail platform on AWS (SES, S3, SQS, Lambda in Go, DynamoDB single table, CDK in TypeScript, React webmail). Portfolio project, owned by one person.

- **Design**: `docs/architecture.md`, decisions in `docs/decisions.md` (ADR-001 … ADR-015), plan in `docs/roadmap.md`.
- **Status**: GitHub milestones and issues (`gh issue list --milestone "Phase 1: MVP webmail"`) are the source of truth, not the roadmap file.
- **Handoff**: if `.claude/handoffs/NEXT.md` exists (local only, not in git), read it first. It holds the live environment and the next steps.

## Talking to the owner

- Reply in **Thai**. Keep code, commands and technical terms in English. Progress notes between tool calls are in Thai too.
- Ask before anything that changes live accounts (see "Deploy policy"). Everything else on GitHub (branches, PRs, issues, merges of code-only PRs) is delegated.

## Layout and commands

| Path | What |
|---|---|
| `backend/` | Go module. `internal/` has `api` (webmail HTTP handlers), `auth`, `dnsrecords`, `mailparse`, `routing`, `store` (DynamoDB), `ingest` and `rulesets`; `storetest` makes DynamoDB Local tables, `integration` tests the handlers on the real store (tenant isolation, #24), and `e2e` runs the whole API locally for the browser tests in `web/e2e`. `cmd/` holds Lambdas (`api`, `ingest`, `ruleset-activator`, `signin-guard`, `domain-checker` and others) and `mailctl` (operator CLI) |
| `infra/` | CDK app. Stacks: `MailGithubOidc`, `MailFoundation`, `MailData`, `MailInbound`, `MailOutbound`, `MailAuth`, `MailApi`, `MailWeb` (CloudFront; `cdk synth` needs `web/dist`), and `MailAccess` (manual deploy only). Physical names live in `lib/names.ts`; Go Lambdas are built by `lib/go-code.ts` |
| `web/` | React + Vite webmail (a placeholder until #17) |

```bash
make test lint build                        # everything CI runs
make ddb-local                              # DynamoDB Local on :8000 (needs Docker/OrbStack: `orb start`)
make e2e                                    # Playwright on the whole local stack (backend/cmd/e2e-server, never deployed; needs ddb-local)
DYNAMODB_ENDPOINT=http://localhost:8000 make backend-test   # store integration tests (skipped without the env)
cd backend && go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run ./...
go run github.com/rhysd/actionlint/cmd/actionlint@latest -no-color   # after editing .github/workflows
```

## Workflow per issue

1. Branch from `main` (`feat/…`, `fix/…`, `docs/…`).
2. TDD: write or extend the tests first and watch them fail.
3. `make test lint`. Go coverage stays ≥ 80% per package; infra tests use `aws-cdk-lib/assertions`.
4. Conventional commits, with no Co-Authored-By trailer. Open the PR with `gh pr create`, linking the issue.
5. Review with a background agent while CI runs. Use `ecc:go-reviewer` for Go, `ecc:typescript-reviewer` for TypeScript, and `ecc:security-reviewer` for IAM, auth or untrusted input. Fix CRITICAL, HIGH and the cheap MEDIUM findings, then comment a resolution table on the PR.
6. Once CI is green: `gh pr merge <n> --rebase --delete-branch`. Close or update the issue.

## Deploy policy

A merge to `main` runs `cdk deploy --all` through GitHub OIDC.

- **Ask the owner before merging** any PR that creates or changes AWS resources (new stacks or resources, IAM, SES or account settings). Show the `cdk diff` first: `cd infra && AWS_PROFILE=default npx cdk diff <Stack> -c alertEmail=<owner alert email> -c authMailFrom=<sender>`.
- Code-only changes to existing Lambdas can merge after CI and review.
- **Ask before** Cloudflare DNS changes and account-level actions: SES identities, the receipt rule set, Organizations and Identity Center.
- `MailAccess` (human access) is never deployed by CI. Deploy it by hand, after asking (ADR-014).

## AWS access

- **The owner's choice: use `AWS_PROFILE=default AWS_REGION=ap-southeast-1` for all AWS work.** This is the root user, with short sessions from `aws login`; there are no access keys. When the session expires, ask the owner to run `! aws login`.
- Root bypasses every guardrail. Check resource names before each write, and keep asking before changes as "Deploy policy" says.
- The Identity Center profiles from ADR-014 (`mail` operator, `mail-admin`) still exist but are not used. If the owner resets SSO, ask whether to switch back.
- Every Lambda, queue, table, bucket and state machine still uses the `aws-serverless-mail-*` prefix (`infra/test/app.test.ts` enforces it), so the operator role keeps working.

## Privacy and secrets (ADR-013)

- Never write real hostnames, the real mail domain, AWS account IDs or personal emails into the repo, issues, PRs or CI logs.
- Docs use `example.net` / `<web-host>` placeholders.
- Real values live in GitHub secrets, local CDK context and Claude's memory.
- Logs must not contain email addresses: log SES message IDs and user IDs only.

## Gotchas on this machine

- The shell is **zsh**: an unquoted `$var` is not word-split, `status` is read-only (use `rc`), and `$VAR:r` is a modifier (write `${VAR}:r…`).
- `ls` is aliased and can hang: use `find` or `/bin/ls`.
- A foreground `sleep` is blocked. Poll with `timeout N bash -c 'until <check>; do sleep 5; done'`.
- A GateGuard hook asks for facts (callers, no duplicate, the owner's instruction) before the first write to a new file. Run a plain `grep`/`find` search first, then state the facts.
- Piping a command into `| tail` hides its exit code. Check the exit status before chaining `&& git commit`.
