import { expect, type Page } from '@playwright/test'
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

  const more = page.getByRole('button', { name: `More actions for ${local}@${domain}` })
  await more.click()
  await page.getByRole('menuitem', { name: 'Reset sign-in' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Reset', exact: true }).click()
  await expect(details).toContainText('Temp-e2e-password-2')
  await expect(details.locator(':focus')).toHaveCount(1)
  await details.getByRole('button', { name: 'Done' }).click()
  await expect(more).toBeFocused()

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
  await page.getByRole('tab', { name: 'Settings' }).click()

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

/** Adds a mailbox on the seeded domain and leaves the page on its Mailboxes tab. */
async function addMailbox(page: Page, local: string) {
  await signInToMail(page, superAdmin)
  await page.getByRole('link', { name: 'Admin' }).click()
  await page.getByRole('link', { name: domain, exact: true }).click()
  await page.getByRole('tab', { name: 'Mailboxes' }).click()
  await page.getByRole('button', { name: 'Add mailbox' }).click()
  const add = page.getByRole('dialog', { name: 'Add mailbox' })
  await add.getByLabel('Name').fill(local)
  await add.getByRole('button', { name: 'Add', exact: true }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Done' }).click()
  await expect(page.getByRole('table', { name: 'Mailboxes' }).getByText(`${local}@${domain}`)).toBeVisible()
}

async function askToDelete(page: Page, email: string) {
  await page.getByRole('button', { name: `More actions for ${email}` }).click()
  await page.getByRole('menuitem', { name: 'Delete mailbox' }).click()
  return page.getByRole('alertdialog', { name: `Permanently delete ${email}?` })
}

test('a mailbox is deleted only by typing its address, and its owner can send nothing more', async ({ page, signedInAs }) => {
  const local = `gone${Date.now().toString(36)}`
  const email = `${local}@${domain}`
  await addMailbox(page, local)
  const owner = await signedInAs(email)

  const dialog = await askToDelete(page, email)
  const remove = dialog.getByRole('button', { name: 'Delete mailbox' })
  await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused()
  // Neither a click beside the dialog nor Enter in the field does anything.
  await page.mouse.click(5, 5)
  await expect(dialog).toBeVisible()
  await expect(remove).toBeDisabled()
  await dialog.getByRole('checkbox').check()
  await expect(remove).toBeDisabled()
  await dialog.getByLabel(`Type ${email} to confirm`).fill(email)
  await dialog.getByLabel(`Type ${email} to confirm`).press('Enter')
  await expect(remove).toBeEnabled()
  await remove.click()

  await expect(page.getByText(`${email} was deleted.`)).toBeVisible()
  await expect(dialog).toBeHidden()
  await expect(page.getByRole('button', { name: 'Add mailbox' })).toBeFocused()
  await page.reload()
  const mailboxes = page.getByRole('table', { name: 'Mailboxes' })
  await expect(mailboxes.getByText(superAdmin)).toBeVisible()
  await expect(mailboxes.getByText(email)).toHaveCount(0)
  // The session the owner still has is refused, though a read may still be answered for a minute.
  await owner.getByRole('button', { name: 'New message' }).click()
  const drawer = owner.getByRole('dialog', { name: 'New message' })
  await drawer.getByLabel('To', { exact: true }).fill(superAdmin)
  await drawer.getByLabel('Subject').fill('from a deleted mailbox')
  await drawer.getByRole('button', { name: 'Send' }).click()
  await expect(drawer.getByText('This account is suspended or not set up yet.').first()).toBeVisible()
})

test('a mailbox can be suspended instead, and focus stays with the open dialog', async ({ page }) => {
  const local = `kept${Date.now().toString(36)}`
  const email = `${local}@${domain}`
  await addMailbox(page, local)
  const more = page.getByRole('button', { name: `More actions for ${email}` })

  const dialog = await askToDelete(page, email)
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  await expect(more).toBeFocused()

  await (await askToDelete(page, email)).getByRole('button', { name: 'Suspend instead' }).click()
  const edit = page.getByRole('dialog', { name: `Edit ${email}` })
  await expect(edit.getByLabel('Status')).toHaveValue('SUSPENDED')
  await expect(edit.locator(':focus')).toHaveCount(1)
  await edit.getByRole('button', { name: 'Cancel' }).click()
  await expect(more).toBeFocused()
})

test('a mailbox that an alias points at cannot be deleted before the alias is changed', async ({ page }) => {
  const local = `used${Date.now().toString(36)}`
  const email = `${local}@${domain}`
  await addMailbox(page, local)
  await page.getByRole('tab', { name: 'Aliases' }).click()
  await page.getByRole('button', { name: 'Add alias' }).click()
  const alias = page.getByRole('dialog', { name: 'Add alias' })
  await alias.getByLabel('Name').fill(`to-${local}`)
  await alias.getByLabel('Forward to').fill(email)
  await alias.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByRole('table', { name: 'Aliases' }).getByText(`to-${local}@${domain}`)).toBeVisible()
  await page.getByRole('tab', { name: 'Mailboxes' }).click()

  const dialog = await askToDelete(page, email)

  await expect(dialog).toContainText('cannot be deleted yet')
  await expect(dialog).toContainText(`to-${local}@${domain}`)
  await expect(dialog.getByRole('button', { name: 'Delete mailbox' })).toHaveCount(0)
})
