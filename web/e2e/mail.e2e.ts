import { expect } from '@playwright/test'
import { apiOrigin, signInToMail, superAdmin, test, unique, user, welcomeFile, welcomeTitle } from './session'

test('a user reads a message and downloads its attachment', async ({ page }) => {
  await signInToMail(page, user)
  await page.getByText(welcomeTitle).click()

  const reading = page.getByRole('region', { name: 'Reading pane' })
  // The body renders in a sandboxed frame.
  await expect(reading.frameLocator('iframe').getByText('Hello from the end-to-end tests.')).toBeVisible()
  const download = page.waitForEvent('download')
  await reading.getByRole('button', { name: new RegExp(`^Download ${welcomeFile}`) }).click()
  const file = await download
  expect(file.suggestedFilename()).toBe(welcomeFile)
  const body = await file.createReadStream()
  const chunks: Buffer[] = []
  for await (const chunk of body) chunks.push(chunk as Buffer)
  expect(Buffer.concat(chunks).toString()).toContain('1. Read mail')
})

// #114: the picture loads in the sandboxed frame, under the message's own
// policy, and is not offered as a file. jsdom loads no images.
test('a message shows the images inside it', async ({ page }) => {
  await signInToMail(page, user)
  await page.getByText(welcomeTitle).click()

  const reading = page.getByRole('region', { name: 'Reading pane' })
  const logo = reading.frameLocator('iframe').getByRole('img', { name: 'Logo' })
  await expect(logo).toHaveJSProperty('naturalWidth', 1)
  await expect(reading.getByRole('button', { name: /^Download logo/ })).toHaveCount(0)
})

test('a message with an attachment goes to a local mailbox and to the outside', async ({ page, request, signedInAs }) => {
  const subject = unique('Quarterly report')
  await signInToMail(page, user)
  await page.getByRole('button', { name: 'New message' }).click()
  const compose = page.getByRole('dialog', { name: 'New message' })
  // A new message starts in To, not on the drawer's Close button.
  await expect(compose.getByRole('textbox', { name: 'To', exact: true })).toBeFocused()
  await compose.getByRole('textbox', { name: 'To', exact: true }).fill(`${superAdmin}, partner@example.info`)
  await compose.getByRole('textbox', { name: 'Subject', exact: true }).fill(subject)
  await compose.getByRole('textbox', { name: 'Message' }).fill('The report is attached.')
  await compose.locator('input[type="file"]').setInputFiles({
    name: 'report.txt',
    mimeType: 'text/plain',
    buffer: Buffer.from('revenue up'),
  })
  await expect(compose.getByText('report.txt')).toBeVisible()
  await compose.getByRole('button', { name: 'Send' }).click()
  await expect(page.locator('.fui-ToastTitle', { hasText: 'Message sent' })).toBeVisible()

  // The sender's Sent folder keeps a copy.
  await page.getByRole('link', { name: /^Sent/ }).click()
  await expect(page.getByText(subject)).toBeVisible()

  // The local recipient gets it, with the file.
  const admin = await signedInAs(superAdmin)
  await admin.getByText(subject).click()
  await expect(admin.getByRole('region', { name: 'Reading pane' }).getByRole('button', { name: /^Download report\.txt/ })).toBeVisible()

  // The outside recipient's copy went to SES.
  const sent = (await (await request.get(`${apiOrigin}/__e2e/sent`)).json()) as { to: string[]; raw: string }[]
  const outside = sent.find((m) => m.raw.includes(subject))
  expect(outside?.to).toEqual(['partner@example.info'])
  expect(outside?.raw).toContain('report.txt')
})

test('recipients see the sender name set in the account menu', async ({ page, request, signedInAs }) => {
  const subject = unique('Under my name')
  await signInToMail(page, user)
  await page.getByRole('button', { name: /^Account:/ }).click()
  await page.getByRole('menuitem', { name: 'Sender name' }).click()
  const panel = page.getByRole('dialog', { name: 'Sender name' })
  await panel.getByRole('textbox', { name: 'Your name' }).fill('อลิซ Example')
  await panel.getByRole('button', { name: 'Save' }).click()
  await expect(panel).toBeHidden()

  await page.getByRole('button', { name: 'New message' }).click()
  const compose = page.getByRole('dialog', { name: 'New message' })
  await expect(compose.getByRole('combobox', { name: 'From' })).toContainText(`อลิซ Example <${user}>`)
  await compose.getByRole('textbox', { name: 'To', exact: true }).fill(`${superAdmin}, partner@example.info`)
  await compose.getByRole('textbox', { name: 'Subject', exact: true }).fill(subject)
  await compose.getByRole('button', { name: 'Send' }).click()
  await expect(page.locator('.fui-ToastTitle', { hasText: 'Message sent' })).toBeVisible()

  // A mailbox on the platform shows the name, and so does the header that goes outside.
  const admin = await signedInAs(superAdmin)
  await admin.getByText(subject).click()
  await expect(admin.getByRole('region', { name: 'Reading pane' })).toContainText('อลิซ Example')
  const sent = (await (await request.get(`${apiOrigin}/__e2e/sent`)).json()) as { to: string[]; raw: string }[]
  const header = sent.find((m) => m.raw.includes(subject))?.raw.match(/^From: =\?utf-8\?.*$/im)?.[0]
  expect(header).toContain(`<${user}>`)
})

// #114: a settings panel opens from state, so Fluent did not give focus back
// when it closed; it was left on the page body. jsdom cannot check this.
test('a settings panel gives focus back to the account menu when it closes', async ({ page }) => {
  await signInToMail(page, user)
  const account = page.getByRole('button', { name: /^Account:/ })

  for (const panel of ['Automatic reply', 'Security']) {
    await account.click()
    await page.getByRole('menuitem', { name: panel }).click()
    const drawer = page.getByRole('dialog', { name: panel })
    await drawer.getByRole('button', { name: 'Close' }).first().click()
    await expect(drawer).toBeHidden()

    await expect(account).toBeFocused()
  }
})
