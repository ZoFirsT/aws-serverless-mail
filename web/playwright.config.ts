import { defineConfig, devices } from '@playwright/test'

/**
 * Browser end-to-end tests (#24) against the whole stack on this machine:
 * the Go API, store and sender from `backend/cmd/e2e-server` on DynamoDB
 * Local and an in-process S3, behind the Vite dev server. Only Cognito is
 * faked, in the browser (e2e/fakeAws.ts).
 *
 *   make ddb-local && npm run e2e
 */
const api = 'http://127.0.0.1:8787'
// Not Vite's usual 5173, so a dev server proxying elsewhere is never reused.
const web = 'http://127.0.0.1:5174'

export default defineConfig({
  testDir: 'e2e',
  testMatch: '*.e2e.ts',
  // The tests share one seeded deployment; each uses its own subjects.
  workers: 1,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  use: {
    baseURL: web,
    locale: 'en-US',
    timezoneId: 'Asia/Bangkok',
    trace: 'retain-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: [
    {
      command: 'go run ./cmd/e2e-server',
      cwd: '../backend',
      url: `${api}/config.json`,
      env: { DYNAMODB_ENDPOINT: process.env.DYNAMODB_ENDPOINT ?? 'http://localhost:8000' },
      reuseExistingServer: !process.env.CI,
      timeout: 120_000,
    },
    {
      command: 'npm run dev -- --host 127.0.0.1 --port 5174 --strictPort',
      url: web,
      env: { MAIL_WEB_ORIGIN: api },
      reuseExistingServer: false,
    },
  ],
})
