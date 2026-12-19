import { expect } from '@playwright/test'
import { domain, signInToMail, superAdmin, test } from './session'

test('a super admin adds a domain, then a mailbox whose owner can sign in', async ({ page, signedInAs }) => {
  const newDomain = `d${Date.now().toString(36)}.example`
  const local = `carol${Date.now().toString(36)}`
  await signInToMail(page, superAdmin)
  await page.getByRole('link', { name: 'Admin' }).click()

  await page.getByRole('button', { name: 'Add domain' }).click()
  const add = page.getByRole('dialog', { name: 'Add domain' })
  await add.getByLabel('Domain name').fill(newDomain)
  await add.getByRole('button', { name: 'Add', exact: true }).click()
  // Adding opens the new domain's page.
  const detail = page.getByRole('region', { name: newDomain })
  await expect(detail.getByRole('heading', { name: newDomain })).toBeVisible()
  await expect(detail).toContainText('Waiting for DNS')

  await page.goto('/')
  await page.getByRole('link', { name: 'Admin' }).click()
  await page.getByRole('link', { name: domain, exact: true }).click()
  await page.getByRole('tab', { name: 'Mailboxes' }).click()
  await page.getByRole('button', { name: 'Add mailbox' }).click()
  const mailbox = page.getByRole('dialog', { name: 'Add mailbox' })
  await mailbox.getByLabel('Name').fill(local)
  await mailbox.getByRole('button', { name: 'Add', exact: true }).click()
  // The temporary password is shown once, to pass on by hand.
  const details = page.getByRole('alertdialog', { name: `Sign-in details for ${local}@${domain}` })
  await expect(details).toContainText('Temp-e2e-password-1')
  await details.getByRole('button', { name: 'Done' }).click()
  await expect(page.getByRole('table', { name: 'Mailboxes' }).getByText(`${local}@${domain}`)).toBeVisible()

  await page.getByRole('button', { name: `Reset sign-in of ${local}@${domain}` }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Reset', exact: true }).click()
  await expect(details).toContainText('Temp-e2e-password-2')
  await details.getByRole('button', { name: 'Done' }).click()

  const carol = await signedInAs(`${local}@${domain}`)
  await expect(carol.getByText('No messages in this folder.')).toBeVisible()
})
