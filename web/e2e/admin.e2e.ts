import { expect, test } from '@playwright/test'
import { domain, signInToMail, superAdmin } from './session'

test('a super admin adds a domain, then a mailbox whose owner can sign in', async ({ page, browser }) => {
  const newDomain = `d${Date.now().toString(36)}.example`
  const local = `carol${Date.now().toString(36)}`
  await signInToMail(page, superAdmin)
  await page.getByRole('link', { name: 'Admin' }).click()

  await page.getByRole('button', { name: 'Add domain' }).click()
  const add = page.getByRole('dialog', { name: 'Add domain' })
  await add.getByLabel('Domain name').fill(newDomain)
  await add.getByRole('button', { name: 'Add', exact: true }).click()
  await expect(page.getByText(newDomain).first()).toBeVisible()
  await expect(page.getByText('Waiting for DNS').first()).toBeVisible()

  await page.goto('/')
  await page.getByRole('link', { name: 'Admin' }).click()
  await page.getByRole('link', { name: domain, exact: true }).click()
  await page.getByRole('tab', { name: 'Mailboxes' }).click()
  await page.getByRole('button', { name: 'Add mailbox' }).click()
  const mailbox = page.getByRole('dialog', { name: 'Add mailbox' })
  await mailbox.getByLabel('Name').fill(local)
  await mailbox.getByRole('button', { name: 'Add', exact: true }).click()
  await expect(page.getByRole('table', { name: 'Mailboxes' }).getByText(`${local}@${domain}`)).toBeVisible()

  const carol = await (await browser.newContext()).newPage()
  await signInToMail(carol, `${local}@${domain}`)
  await expect(carol.getByText('No messages in this folder.')).toBeVisible()
})
