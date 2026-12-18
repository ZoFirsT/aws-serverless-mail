import { expect, test } from '@playwright/test'
import { unknownUser } from './fakeAws'
import { signIn, signInToMail, user, welcomeTitle } from './session'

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
