import { expect, type APIRequestContext } from '@playwright/test'
import { fakeCognito, unknownUser } from './fakeAws'
import { apiOrigin, signIn, signInToMail, test, user, welcomeTitle } from './session'

interface Letter {
  readonly to: string
  readonly text: string
}

/** The code in the newest message the platform sent to an address. */
async function codeSentTo(request: APIRequestContext, address: string): Promise<string> {
  const letters = (await (await request.get(`${apiOrigin}/__e2e/letters`)).json()) as Letter[]
  const code = letters
    .filter((letter) => letter.to === address)
    .at(-1)
    ?.text.match(/[0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{4}/)
  return code?.[0] ?? ''
}

test('a user signs in and sees their inbox', async ({ page }) => {
  await signInToMail(page, user)
  await expect(page.getByText(welcomeTitle)).toBeVisible()
})

test('a refused sign-in stays on the sign-in page with an error', async ({ page }) => {
  await signIn(page, unknownUser)
  await expect(page.getByRole('alert')).toContainText('Incorrect email or password.')
  await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible()
})

test('signing out returns to the sign-in page', async ({ page }) => {
  await signInToMail(page, user)
  await page.getByRole('button', { name: /Account/ }).click()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  await expect(page.getByLabel('Email')).toBeVisible()
})

test('a user sets a recovery address, and gets back in with it after forgetting the password', async ({ page, browser, request }) => {
  const outside = 'alice@example.info'
  await signInToMail(page, user)
  await page.getByRole('button', { name: /Account/ }).click()
  await page.getByRole('menuitem', { name: 'Password recovery' }).click()
  const panel = page.getByRole('dialog', { name: 'Password recovery' })
  await panel.getByLabel('Recovery address').fill(outside)
  await panel.getByRole('button', { name: 'Send a code' }).click()
  await expect(panel.getByRole('status')).toContainText(`We sent a code to ${outside}`)
  await panel.getByLabel('Code').fill(await codeSentTo(request, outside))
  await panel.getByRole('button', { name: 'Confirm the address' }).click()
  await expect(panel.getByRole('status')).toContainText(`a code goes to ${outside}`)

  // Another browser, where nobody is signed in.
  const elsewhere = await browser.newContext()
  const forgotten = await elsewhere.newPage()
  await fakeCognito(forgotten, { temporaryPassword: true })
  await forgotten.goto('/')
  await forgotten.getByLabel('Email').fill(user)
  await forgotten.getByRole('button', { name: 'Forgot your password?' }).click()
  await forgotten.getByRole('button', { name: 'Send a code' }).click()
  // The code is sent once the next form shows.
  await expect(forgotten.getByLabel('Code from the email')).toBeVisible()
  await forgotten.getByLabel('Code from the email').fill(await codeSentTo(request, outside))
  await forgotten.getByRole('button', { name: 'Continue' }).click()

  await forgotten.getByLabel(/^New password/).fill('A-much-better-pw-1')
  await forgotten.getByLabel('Confirm new password').fill('A-much-better-pw-1')
  await forgotten.getByRole('button', { name: 'Set password' }).click()
  await expect(forgotten.getByRole('button', { name: 'New message' })).toBeVisible()
  await expect(forgotten.getByText(welcomeTitle)).toBeVisible()
  await elsewhere.close()

  await panel.getByRole('button', { name: 'Remove the address' }).click()
  await expect(panel.getByLabel('Recovery address')).toHaveValue('')
})
