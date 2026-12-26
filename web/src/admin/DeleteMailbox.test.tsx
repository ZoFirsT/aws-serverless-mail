import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it } from 'vitest'
import { ApiError } from '../api/client'
import { fakeApi } from '../test/fakes'
import { renderAdmin, VIEWER_ID } from './testUtils'
import type { AdminRole, DirectoryUser, DomainSummary } from './types'

const GIB = 1024 ** 3
const DOMAIN: DomainSummary = { name: 'example.net', status: 'ACTIVE', type: 'PRIMARY' }
const BASE = '/api/admin/domains/example.net'
const USERS = `${BASE}/users?limit=50`
const DELETE_ALICE = `DELETE ${BASE}/users/alice?userId=id-alice`

function user(local: string, extra: Partial<DirectoryUser> = {}): DirectoryUser {
  return {
    userId: `id-${local}`,
    email: `${local}@example.net`,
    role: 'USER',
    status: 'ACTIVE',
    quotaBytes: 5 * GIB,
    usedBytes: GIB,
    signIn: true,
    ...extra,
  }
}

const HELLO = user('hello', { userId: VIEWER_ID, role: 'DOMAIN_ADMIN' })
const ALICE = user('alice')
const ROOT = user('root', { role: 'SUPER_ADMIN' })
const NEWBIE = user('newbie', { role: undefined, status: undefined, signIn: false, usedBytes: 0 })
const LISTED = { data: [ALICE, HELLO, NEWBIE, ROOT], meta: {} }

type Answers = Parameters<typeof fakeApi>[0]

function answers(overrides: Answers = {}): Answers {
  return {
    [BASE]: { data: { domain: DOMAIN, dns: null }, meta: { dnsPending: true } },
    [USERS]: LISTED,
    [`${BASE}/aliases`]: { data: [{ email: 'sales@example.net', targets: ['hello@example.net'] }], meta: {} },
    [DELETE_ALICE]: { data: undefined, meta: {} },
    ...overrides,
  }
}

function open(table: Answers = answers(), role: AdminRole = 'DOMAIN_ADMIN') {
  return renderAdmin('/admin/domains/example.net/users', role, fakeApi(table))
}

async function askToDelete(email: string) {
  await userEvent.click(await screen.findByRole('button', { name: `More actions for ${email}` }))
  await userEvent.click(await screen.findByRole('menuitem', { name: 'Delete mailbox' }))
  return screen.findByRole('alertdialog', { name: `Permanently delete ${email}?` })
}

async function confirmFor(dialog: HTMLElement, typed: string) {
  await userEvent.click(within(dialog).getByRole('checkbox'))
  await userEvent.type(within(dialog).getByRole('textbox'), typed)
}

const redButton = (dialog: HTMLElement) => within(dialog).getByRole('button', { name: 'Delete mailbox' })
const goneFromList = () => waitFor(() => expect(screen.queryByRole('alertdialog', { hidden: true })).not.toBeInTheDocument())

afterEach(() => window.history.replaceState(null, '', '/'))

describe('Deleting a mailbox', () => {
  it('deletes only once the address is typed and the loss accepted, then says so', async () => {
    const table = answers()
    const api = open(table)
    const dialog = await askToDelete('alice@example.net')

    expect(dialog).toHaveAccessibleDescription('This cannot be undone. The mailbox and its mail cannot be restored.')
    expect(dialog).toHaveTextContent('1 GiB')
    expect(dialog).toHaveTextContent('goes back to its sender')
    expect(redButton(dialog)).toBeDisabled()
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Type alice@example.net to confirm' }), 'alice@example.net')
    expect(redButton(dialog)).toBeDisabled()
    await userEvent.click(within(dialog).getByRole('checkbox', { name: /gone for good/ }))
    expect(redButton(dialog)).toBeEnabled()
    expect(api.send).not.toHaveBeenCalled()

    // There before it says anything, or screen readers would miss what it says.
    const notice = screen.getByRole('status', { hidden: true })
    expect(notice).toBeEmptyDOMElement()
    table[USERS] = { data: [HELLO, NEWBIE, ROOT], meta: {} }
    await userEvent.click(redButton(dialog))

    await waitFor(() => expect(notice).toHaveTextContent('alice@example.net was deleted.'))
    expect(api.send).toHaveBeenCalledExactlyOnceWith('DELETE', `${BASE}/users/alice?userId=id-alice`)
    await goneFromList()
    expect(screen.queryByRole('button', { name: 'More actions for alice@example.net' })).not.toBeInTheDocument()
    // The row that opened the dialog is gone, so focus goes to the tab's first action.
    expect(await screen.findByRole('button', { name: 'Add mailbox' })).toHaveFocus()
    await userEvent.click(await screen.findByRole('button', { name: 'Dismiss' }))
    expect(screen.queryByText('alice@example.net was deleted.')).not.toBeInTheDocument()
  })

  it.each([
    ['another address', 'hello@example.net', false],
    ['a part of the address', 'alice', false],
    ['the address in capitals, with a space', ' Alice@Example.net ', true],
  ])('takes %s as the confirmation: %s', async (_, typed, enabled) => {
    open()
    const dialog = await askToDelete('alice@example.net')

    await confirmFor(dialog, typed)

    expect(redButton(dialog).hasAttribute('disabled')).toBe(!enabled)
  })

  it('does not delete on Enter, only on the red button', async () => {
    const api = open()
    const dialog = await askToDelete('alice@example.net')

    await confirmFor(dialog, 'alice@example.net{Enter}')

    expect(api.send).not.toHaveBeenCalled()
    expect(dialog).toBeInTheDocument()
  })

  it('starts on Cancel, which keeps the mailbox and gives focus back', async () => {
    const api = open()
    const dialog = await askToDelete('alice@example.net')
    const cancel = within(dialog).getByRole('button', { name: 'Cancel' })

    expect(cancel).toHaveFocus()
    await userEvent.click(cancel)

    await goneFromList()
    expect(api.send).not.toHaveBeenCalled()
    expect(await screen.findByRole('button', { name: 'More actions for alice@example.net' })).toHaveFocus()
  })

  it('forgets what was typed when it is opened again', async () => {
    open()
    const first = await askToDelete('alice@example.net')
    await confirmFor(first, 'alice@example.net')
    await userEvent.click(within(first).getByRole('button', { name: 'Cancel' }))
    await goneFromList()

    const again = await askToDelete('alice@example.net')

    expect(within(again).getByRole('textbox')).toHaveValue('')
    expect(within(again).getByRole('checkbox')).not.toBeChecked()
    expect(redButton(again)).toBeDisabled()
  })

  it('names what still sends mail to the mailbox, and offers no deletion until that is changed', async () => {
    open(
      answers({
        [BASE]: { data: { domain: { ...DOMAIN, catchAll: 'alice@example.net' }, dns: null }, meta: { dnsPending: true } },
        [`${BASE}/aliases`]: {
          data: [
            { email: 'sales@example.net', targets: ['alice@example.net', 'hello@example.net'] },
            { email: 'info@example.net', targets: ['hello@example.net'] },
          ],
          meta: {},
        },
      }),
    )

    const dialog = await askToDelete('alice@example.net')

    expect(await within(dialog).findByText('sales@example.net')).toBeInTheDocument()
    expect(dialog).toHaveTextContent('cannot be deleted yet')
    expect(dialog).toHaveTextContent('The catch-all of example.net')
    expect(dialog).not.toHaveTextContent('info@example.net')
    expect(within(dialog).queryByRole('textbox')).not.toBeInTheDocument()
    expect(within(dialog).queryByRole('button', { name: 'Delete mailbox' })).not.toBeInTheDocument()
  })

  it('says that new mail goes to the catch-all, when another mailbox has it', async () => {
    open(answers({ [BASE]: { data: { domain: { ...DOMAIN, catchAll: 'hello@example.net' }, dns: null }, meta: { dnsPending: true } } }))

    expect(await askToDelete('alice@example.net')).toHaveTextContent('goes to the catch-all, hello@example.net')
  })

  it('shows why the API refused, and stays open', async () => {
    const refused = new ApiError(409, 'mailbox_in_use', 'an alias on another domain')
    open(answers({ [DELETE_ALICE]: refused }))
    const dialog = await askToDelete('alice@example.net')
    await confirmFor(dialog, 'alice@example.net')

    await userEvent.click(redButton(dialog))

    expect(await within(dialog).findByText(/still gets mail from: an alias on another domain/)).toBeInTheDocument()
    expect(redButton(dialog)).toBeEnabled()
  })

  it('is done when a second try finds the mailbox gone: the first answer was lost', async () => {
    const table = answers({ [DELETE_ALICE]: new TypeError('Failed to fetch') })
    open(table)
    const dialog = await askToDelete('alice@example.net')
    await confirmFor(dialog, 'alice@example.net')
    await userEvent.click(redButton(dialog))
    expect(await within(dialog).findByRole('alert')).toBeInTheDocument()

    table[DELETE_ALICE] = new ApiError(404, 'mailbox_gone', 'this mailbox does not exist, or not any more')
    await userEvent.click(redButton(dialog))

    expect(await screen.findByText('alice@example.net was deleted.')).toBeInTheDocument()
    await goneFromList()
  })

  it('does not call a mailbox deleted when its domain was not found', async () => {
    open(answers({ [DELETE_ALICE]: new ApiError(404, 'not_found', 'no such domain') }))
    const dialog = await askToDelete('alice@example.net')
    await confirmFor(dialog, 'alice@example.net')

    await userEvent.click(redButton(dialog))

    expect(await within(dialog).findByRole('alert')).toBeInTheDocument()
    expect(screen.queryByText('alice@example.net was deleted.')).not.toBeInTheDocument()
  })

  it('cannot be left or sent twice while the mailbox is being deleted', async () => {
    const api = fakeApi(answers())
    api.send.mockReturnValue(new Promise(() => {}))
    renderAdmin('/admin/domains/example.net/users', 'DOMAIN_ADMIN', api)
    const dialog = await askToDelete('alice@example.net')
    await confirmFor(dialog, 'alice@example.net')

    await userEvent.click(redButton(dialog))

    const waiting = await within(dialog).findByRole('button', { name: 'Deleting…' })
    expect(waiting).toHaveFocus()
    expect(within(dialog).getByRole('button', { name: 'Cancel' })).toBeDisabled()
    await userEvent.click(waiting)
    await userEvent.keyboard('{Enter}{Escape}')
    expect(dialog).toBeInTheDocument()
    expect(api.send).toHaveBeenCalledOnce()
  })

  it('leads to suspending instead, which can be undone', async () => {
    const api = open()
    const dialog = await askToDelete('alice@example.net')

    await userEvent.click(within(dialog).getByRole('button', { name: 'Suspend instead' }))

    const edit = await screen.findByRole('dialog', { name: 'Edit alice@example.net' })
    expect(within(edit).getByRole('combobox', { name: 'Status' })).toHaveValue('SUSPENDED')
    expect(api.send).not.toHaveBeenCalled()
  })

  it('deletes a mailbox nobody was invited to, with no word of a sign-in', async () => {
    open()

    const dialog = await askToDelete('newbie@example.net')

    expect(dialog).not.toHaveTextContent('sign-in')
    expect(within(dialog).queryByRole('button', { name: 'Suspend instead' })).not.toBeInTheDocument()
  })

  it('is not offered for the admin themselves or for a super admin', async () => {
    open(answers(), 'SUPER_ADMIN')

    for (const email of ['hello@example.net', 'root@example.net']) {
      await userEvent.click(await screen.findByRole('button', { name: `More actions for ${email}` }))
      await screen.findByRole('menu')
      expect(screen.queryByRole('menuitem', { name: 'Delete mailbox' })).not.toBeInTheDocument()
      await userEvent.keyboard('{Escape}')
      await waitFor(() => expect(screen.queryByRole('menu')).not.toBeInTheDocument())
    }
  })

  it('is not offered on a suspended domain', async () => {
    open(answers({ [BASE]: { data: { domain: { ...DOMAIN, status: 'SUSPENDED' }, dns: null }, meta: { dnsPending: true } } }))

    await screen.findByRole('table', { name: 'Mailboxes' })

    expect(screen.queryByRole('button', { name: /^More actions/ })).not.toBeInTheDocument()
  })
})
