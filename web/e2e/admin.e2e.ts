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
  // Its records but the MX one are in place, so a check activates it: its mail can move next.
  await expect(detail.getByRole('table', { name: 'Step 1: verify the domain' }).getByText('Not checked')).toHaveCount(7)
  await detail.getByRole('button', { name: 'Check now' }).click()
  await expect(detail).toContainText('One step left: move the mail here')
  await expect(detail.getByText('Active', { exact: true })).toBeVisible()
  await expect(detail.getByRole('table', { name: 'Step 1: verify the domain' }).getByText('Found', { exact: true })).toHaveCount(7)
  await expect(detail.getByRole('table', { name: 'Step 2: move the mail here' })).toContainText('Points elsewhere')
  await expect(detail.getByRole('button', { name: 'Checked just now' })).toBeDisabled()
  // Once active, it can also have names of its own.
  const addresses = detail.getByRole('table', { name: 'Addresses' })
  await expect(addresses).toContainText(`mail.${newDomain}`)
  await expect(addresses).toContainText(`mta-sts.${newDomain}`)
  await expect(detail).toContainText('Not set up yet')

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
  // Focus moves into the dialog that replaced the form, and back to the tab after it.
  await expect(details.locator(':focus')).toHaveCount(1)
  await page.keyboard.press('Escape')
  await details.getByRole('button', { name: 'Done' }).click()
  await expect(page.getByRole('button', { name: 'Add mailbox' })).toBeFocused()
  await expect(page.getByRole('table', { name: 'Mailboxes' }).getByText(`${local}@${domain}`)).toBeVisible()

  const reset = page.getByRole('button', { name: `Reset sign-in of ${local}@${domain}` })
  await reset.click()
  await page.getByRole('dialog').getByRole('button', { name: 'Reset', exact: true }).click()
  await expect(details).toContainText('Temp-e2e-password-2')
  await expect(details.locator(':focus')).toHaveCount(1)
  await details.getByRole('button', { name: 'Done' }).click()
  await expect(reset).toBeFocused()

  const carol = await signedInAs(`${local}@${domain}`)
  await expect(carol.getByText('No messages in this folder.')).toBeVisible()
})

test('a super admin deletes a domain nobody uses, by typing its name', async ({ page }) => {
  const unused = `x${Date.now().toString(36)}.example`
  await signInToMail(page, superAdmin)
  await page.getByRole('link', { name: 'Admin' }).click()
  await page.getByRole('button', { name: 'Add domain' }).click()
  const add = page.getByRole('dialog', { name: 'Add domain' })
  await add.getByLabel('Domain name').fill(unused)
  await add.getByRole('button', { name: 'Add', exact: true }).click()
  await page.getByRole('tab', { name: 'Overview' }).click()

  await page.getByRole('button', { name: 'Delete domain' }).click()
  const dialog = page.getByRole('dialog', { name: `Delete ${unused}?` })
  await dialog.getByLabel(`Type ${unused} to confirm`).fill(unused)
  await dialog.getByRole('button', { name: 'Delete domain' }).click()

  const domains = page.getByRole('table', { name: 'Domains' })
  await expect(domains.getByRole('link', { name: domain, exact: true })).toBeVisible()
  await expect(domains.getByRole('link', { name: unused })).toHaveCount(0)
  // The server has it no more either.
  await page.reload()
  await expect(domains.getByRole('link', { name: domain, exact: true })).toBeVisible()
  await expect(domains.getByRole('link', { name: unused })).toHaveCount(0)
})
