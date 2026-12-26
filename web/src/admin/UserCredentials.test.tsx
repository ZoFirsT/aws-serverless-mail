import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/client'
import { fakeApi } from '../test/fakes'
import { renderAdmin, VIEWER_ID } from './testUtils'
import type { DirectoryUser } from './types'

const BASE = '/api/admin/domains/example.net'
const PASSWORD = 'Temp-pass-word-1'

function user(local: string, extra: Partial<DirectoryUser> = {}): DirectoryUser {
  return {
    userId: `id-${local}`,
    email: `${local}@example.net`,
    role: 'USER',
    status: 'ACTIVE',
    quotaBytes: 0,
    usedBytes: 0,
    signIn: true,
    ...extra,
  }
}

const ALICE = user('alice')
const PEOPLE = [
  ALICE,
  user('me', { userId: VIEWER_ID, role: 'DOMAIN_ADMIN' }),
  user('newbie', { role: undefined, status: undefined, signIn: false }),
  user('root', { role: 'SUPER_ADMIN' }),
]

function open(answers: Parameters<typeof fakeApi>[0] = {}) {
  return renderAdmin(
    '/admin/domains/example.net/users',
    'DOMAIN_ADMIN',
    fakeApi({
      [BASE]: { data: { domain: { name: 'example.net', status: 'ACTIVE', type: 'PRIMARY' }, dns: null }, meta: { dnsPending: true } },
      [`${BASE}/users?limit=50`]: { data: PEOPLE, meta: {} },
      ...answers,
    }),
  )
}

async function addMailbox(local: string): Promise<void> {
  await userEvent.click(await screen.findByRole('button', { name: 'Add mailbox' }))
  const form = await screen.findByRole('dialog', { name: 'Add mailbox' })
  await userEvent.type(within(form).getByRole('textbox', { name: 'Name' }), local)
  await userEvent.click(within(form).getByRole('button', { name: 'Add' }))
}

const menuOf = (email: string) => `More actions for ${email}`

async function openReset() {
  await userEvent.click(await screen.findByRole('button', { name: menuOf('alice@example.net') }))
  await userEvent.click(await screen.findByRole('menuitem', { name: 'Reset sign-in' }))
  return screen.findByRole('dialog', { name: 'Reset the sign-in of alice@example.net' })
}

afterEach(() => {
  vi.restoreAllMocks()
  window.history.replaceState(null, '', '/')
})

describe('A new sign-in', () => {
  it('shows the temporary password once and copies a message to send', async () => {
    userEvent.setup() // gives jsdom a clipboard
    open({ [`POST ${BASE}/users`]: { data: { ...user('sales'), temporaryPassword: PASSWORD }, meta: {} } })

    await addMailbox('sales')

    const details = await screen.findByRole('alertdialog', { name: 'Sign-in details for sales@example.net' })
    expect(details).toHaveTextContent(PASSWORD)
    expect(details).toHaveTextContent('shown only once')
    await userEvent.click(within(details).getByRole('button', { name: 'Copy message' }))
    const copied = await navigator.clipboard.readText()
    expect(copied).toContain('sales@example.net')
    expect(copied).toContain(PASSWORD)
    expect(copied).toContain(window.location.origin)
    expect(within(details).getByRole('status')).toHaveTextContent('Copied to the clipboard.')

    await userEvent.click(within(details).getByRole('button', { name: 'Done' }))

    await waitFor(() => expect(screen.queryByText(PASSWORD)).not.toBeInTheDocument())
    expect(screen.getByRole('button', { name: 'Add mailbox' })).toHaveFocus()
  })

  it('keeps the password on screen when Escape is pressed', async () => {
    open({ [`POST ${BASE}/users`]: { data: { ...user('sales'), temporaryPassword: PASSWORD }, meta: {} } })
    await addMailbox('sales')
    const details = await screen.findByRole('alertdialog')

    within(details).getByRole('button', { name: 'Copy message' }).focus()
    await userEvent.keyboard('{Escape}')

    expect(screen.getByRole('alertdialog')).toHaveTextContent(PASSWORD)
  })

  it('says to copy by hand when the browser refuses the clipboard', async () => {
    userEvent.setup()
    open({ [`POST ${BASE}/users`]: { data: { ...user('sales'), temporaryPassword: PASSWORD }, meta: {} } })
    await addMailbox('sales')
    const details = await screen.findByRole('alertdialog')
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('denied'))

    await userEvent.click(within(details).getByRole('button', { name: 'Copy message' }))

    expect(await within(details).findByText(/did not allow copying/)).toBeInTheDocument()
    expect(details).toHaveTextContent(PASSWORD)
  })

  it('shows it for a mailbox invited later, too', async () => {
    open({ [`POST ${BASE}/users/newbie/invite`]: { data: { ...user('newbie'), temporaryPassword: PASSWORD }, meta: {} } })

    await userEvent.click(await screen.findByRole('button', { name: 'Invite newbie@example.net' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Create sign-in' }))

    expect(await screen.findByRole('alertdialog', { name: 'Sign-in details for newbie@example.net' })).toHaveTextContent(PASSWORD)
  })
})

describe('Resetting a sign-in', () => {
  it('gives a forgotten password a new temporary one', async () => {
    const api = open({ [`POST ${BASE}/users/alice/password-reset`]: { data: { ...ALICE, temporaryPassword: PASSWORD }, meta: {} } })

    const dialog = await openReset()
    expect(within(dialog).getByRole('radio', { name: /Forgotten password/ })).toBeChecked()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Reset' }))

    expect(api.send).toHaveBeenCalledWith('POST', `${BASE}/users/alice/password-reset`, {})
    const details = await screen.findByRole('alertdialog', { name: 'Sign-in details for alice@example.net' })
    expect(details).toHaveTextContent(PASSWORD)
    await userEvent.click(within(details).getByRole('button', { name: 'Done' }))
    await waitFor(() => expect(screen.getByRole('button', { name: menuOf('alice@example.net') })).toHaveFocus())
  })

  it('removes a lost authenticator app and says what happens next', async () => {
    const api = open({ [`POST ${BASE}/users/alice/totp-reset`]: { data: ALICE, meta: {} } })

    const dialog = await openReset()
    await userEvent.click(within(dialog).getByRole('radio', { name: /Lost or new phone/ }))
    expect(dialog).toHaveTextContent('Make sure it is really them')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Reset' }))

    expect(api.send).toHaveBeenCalledWith('POST', `${BASE}/users/alice/totp-reset`, {})
    expect(await screen.findByText(/alice@example.net sets up a new authenticator app/)).toBeInTheDocument()
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  })

  it('keeps the dialog open and says to try again when the reset fails', async () => {
    open({ [`POST ${BASE}/users/alice/password-reset`]: new ApiError(502, 'reset_failed', 'upstream') })

    const dialog = await openReset()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Reset' }))

    expect(await within(dialog).findByText(/could not be reset completely/)).toBeInTheDocument()
  })

  it('is not offered for the admin, a super admin or a mailbox with no sign-in', async () => {
    open()

    await screen.findByRole('button', { name: menuOf('alice@example.net') })
    const offered: string[] = []
    for (const button of screen.queryAllByRole('button', { name: /^More actions for/ })) {
      await userEvent.click(button)
      await screen.findByRole('menu')
      if (screen.queryByRole('menuitem', { name: 'Reset sign-in' })) {
        offered.push(button.getAttribute('aria-label') ?? '')
      }
      await userEvent.keyboard('{Escape}')
      await waitFor(() => expect(screen.queryByRole('menu')).not.toBeInTheDocument())
    }
    expect(offered).toEqual([menuOf('alice@example.net')])
  })
})
