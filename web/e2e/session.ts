import { test as base, expect, type BrowserContext, type Page } from '@playwright/test'
import { fakeCognito, localS3Downloads } from './fakeAws'

/** The seeded deployment (backend/internal/e2e/seed.go). */
export const domain = 'example.com'
export const superAdmin = `root@${domain}`
export const user = `alice@${domain}`
export const welcomeTitle = 'Welcome to the E2E mailbox'
export const welcomeFile = 'agenda.txt'
export const apiOrigin = 'http://127.0.0.1:8787'

/** Signs in through the sign-in page, as email. */
export async function signIn(page: Page, email: string) {
  await fakeCognito(page)
  await localS3Downloads(page)
  await page.goto('/')
  await page.getByLabel('Email').fill(email)
  await page.getByLabel('Password').fill('any-password-the-fake-pool-accepts')
  await page.getByRole('button', { name: 'Sign in' }).click()
}

/** Signs in and waits for the mailbox. */
export async function signInToMail(page: Page, email: string) {
  await signIn(page, email)
  await expect(page.getByRole('button', { name: 'New message' })).toBeVisible()
}

/** A subject no other test uses. */
export const unique = (what: string) => `${what} ${Date.now().toString(36)}`

/**
 * The test API with signedInAs: a page for another person, in its own
 * browser context (traced like the main page, as every context the browser
 * fixture makes is), closed after the test.
 */
export const test = base.extend<{ signedInAs: (email: string) => Promise<Page> }>({
  signedInAs: async ({ browser }, provide) => {
    const contexts: BrowserContext[] = []
    await provide(async (email) => {
      const context = await browser.newContext()
      contexts.push(context)
      const page = await context.newPage()
      await signInToMail(page, email)
      return page
    })
    await Promise.all(contexts.map((context) => context.close()))
  },
})

/** Opens a section of the settings from the account menu, as a reader would. */
export async function openSettings(page: Page, section: string): Promise<void> {
  await page.getByRole('button', { name: /^Account:/ }).click()
  await page.getByRole('menuitem', { name: 'Settings' }).click()
  await page.getByRole('navigation', { name: 'Settings' }).getByRole('link', { name: section }).click()
  await expect(page.getByRole('heading', { level: 1, name: section })).toBeVisible()
}
