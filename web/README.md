# web

React + TypeScript + Vite webmail and admin UI for aws-serverless-mail.

```bash
npm ci
MAIL_WEB_ORIGIN=https://<web-host> npm run dev   # dev server using a deployment's /config.json and /api
npm test           # vitest + Testing Library
npm run lint       # oxlint
npm run build      # type-check + production build
```

See [docs/architecture.md](../docs/architecture.md#10-webmail-frontend) for the design.

## Layout

| Path | What |
|---|---|
| `src/boot.ts`, `src/config.ts` | Read `/config.json` (published by MailWeb) and wire Amplify Auth to the API client |
| `src/auth/` | Cognito through Amplify (SRP), sign-in page with the new-password and TOTP steps |
| `src/api/` | Fetch client for the `{data, meta}` / `{error}` envelope, React Query hooks, API types |
| `src/mail/` | Folder navigation, virtualized message list, reading pane (sandboxed `srcdoc` iframe) |
| `src/shell/`, `src/theme.ts` | Fluent UI 2 theme and the console-style top bar |
