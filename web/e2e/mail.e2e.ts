import { expect } from '@playwright/test'
import { apiOrigin, openSettings, signInToMail, superAdmin, test, unique, user, welcomeFile, welcomeTitle } from './session'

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

test('recipients see the sender name set in the settings', async ({ page, request, signedInAs }) => {
  const subject = unique('Under my name')
  await signInToMail(page, user)
  await openSettings(page, 'Name and signature')
  const card = page.getByRole('form', { name: 'Sender name' })
  await card.getByRole('textbox', { name: 'Your name' }).fill('อลิซ Example')
  await card.getByRole('button', { name: 'Save' }).click()
  await expect(card.getByRole('status')).toHaveText('Saved')
  await page.getByRole('link', { name: 'Back to mail' }).click()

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

// A real browser, for what jsdom cannot show: where focus goes, and a reload.
test('the settings start the keyboard on the section, and keep a change until it is saved', async ({ page }) => {
  await signInToMail(page, user)
  await openSettings(page, 'Automatic reply')
  await expect(page.getByRole('heading', { level: 1, name: 'Automatic reply' })).toBeFocused()

  const message = page.getByRole('textbox', { name: 'Message' })
  await message.fill('Back on Monday.')
  await page.getByRole('navigation', { name: 'Settings' }).getByRole('link', { name: 'Forwarding' }).click()
  const ask = page.getByRole('alertdialog', { name: 'Leave without saving?' })
  await ask.getByRole('button', { name: 'Cancel' }).click()
  await expect(message).toHaveValue('Back on Monday.')

  // The back button asks too, and staying keeps both the address and the text.
  await page.goBack()
  await ask.getByRole('button', { name: 'Cancel' }).click()
  await expect(page).toHaveURL(/\/settings\/vacation$/)
  await expect(message).toHaveValue('Back on Monday.')
  await page.goBack()
  await ask.getByRole('button', { name: 'Leave' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Name and signature' })).toBeVisible()

  await page.goForward()
  await message.fill('Back on Monday.')
  await page.getByRole('button', { name: 'Discard changes' }).click()
  await expect(message).toHaveValue('')

  // A section is a page of its own: it comes back after a reload.
  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name: 'Automatic reply' })).toBeVisible()
})
