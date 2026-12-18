import { expect } from '@playwright/test'
import { signInToMail, superAdmin, test, unique, user } from './session'

// #86: a draft keeps its files, and sends them from Drafts.
test('a draft keeps its attachment after closing, and sends it from Drafts', async ({ page, signedInAs }) => {
  const subject = unique('Draft with a file')
  await signInToMail(page, user)
  await page.getByRole('button', { name: 'New message' }).click()
  const compose = page.getByRole('dialog', { name: 'New message' })
  await compose.getByRole('textbox', { name: 'Subject', exact: true }).fill(subject)
  await compose.locator('input[type="file"]').setInputFiles({
    name: 'plan.txt',
    mimeType: 'text/plain',
    buffer: Buffer.from('the plan'),
  })
  await expect(compose.getByText('plan.txt')).toBeVisible()
  await expect(compose.getByText('Draft saved')).toBeVisible({ timeout: 20_000 })

  // Closing asks nothing: the file is kept in the draft.
  await compose.getByRole('button', { name: 'Close' }).click()
  await expect(compose).toBeHidden()

  await page.getByRole('link', { name: /^Drafts/ }).click()
  await page.getByText(subject).click()
  await page.getByRole('button', { name: 'Edit draft' }).click()
  // includeHidden: Edit draft hands focus back to the message list, which
  // leaves the drawer aria-hidden (see the next test). A mouse user still
  // sees and uses it, as this test does.
  const draft = page.getByRole('dialog', { name: 'Draft', includeHidden: true })
  await expect(draft.getByText('plan.txt')).toBeVisible()
  await draft.getByRole('textbox', { name: 'To', exact: true, includeHidden: true }).fill(superAdmin)
  await draft.getByRole('button', { name: 'Send', includeHidden: true }).click()
  await expect(page.locator('.fui-ToastTitle', { hasText: 'Message sent' })).toBeVisible()

  const admin = await signedInAs(superAdmin)
  await admin.getByText(subject).click()
  await expect(admin.getByRole('region', { name: 'Reading pane' }).getByRole('button', { name: /^Download plan\.txt/ })).toBeVisible()
})

test('Edit draft moves focus into the draft', async ({ page }) => {
  test.fail(true, 'Known bug, for the Phase 1 test round: MessageView calls onClose after compose, and onClose focuses the message list')
  const subject = unique('Focus')
  await signInToMail(page, user)
  await page.getByRole('button', { name: 'New message' }).click()
  const compose = page.getByRole('dialog', { name: 'New message' })
  await compose.getByRole('textbox', { name: 'Subject', exact: true }).fill(subject)
  await expect(compose.getByText('Draft saved')).toBeVisible({ timeout: 20_000 })
  await compose.getByRole('button', { name: 'Close' }).click()

  await page.getByRole('link', { name: /^Drafts/ }).click()
  await page.getByText(subject).click()
  await page.getByRole('button', { name: 'Edit draft' }).click()
  // Only the focus check below may fail: the drawer is found even while
  // it is aria-hidden.
  const draft = page.getByRole('dialog', { name: 'Draft', includeHidden: true })
  await expect(draft.getByRole('textbox', { name: 'Subject', exact: true, includeHidden: true })).toHaveValue(subject)
  await expect.poll(() => page.evaluate(() => !!document.activeElement?.closest('[role="dialog"]')), { timeout: 3_000 }).toBe(true)
})
