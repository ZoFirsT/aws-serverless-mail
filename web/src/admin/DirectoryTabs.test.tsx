import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/client'
import { fakeApi, fakeScreen } from '../test/fakes'
import { renderAdmin, VIEWER_ID } from './testUtils'
import type { AdminRole, DirectoryUser, DomainSummary } from './types'

const GIB = 1024 ** 3
const DOMAIN: DomainSummary = { name: 'example.net', status: 'ACTIVE', type: 'PRIMARY' }
const BASE = '/api/admin/domains/example.net'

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

function withPassword(local: string) {
  return { ...user(local), temporaryPassword: 'Temp-pass-word-1' }
}

const HELLO = user('hello', { userId: VIEWER_ID, role: 'DOMAIN_ADMIN' })
const ALICE = user('alice')
const ROOT = user('root', { role: 'SUPER_ADMIN', quotaBytes: 0 })
const NEWBIE = user('newbie', { role: undefined, status: undefined, signIn: false, usedBytes: 0 })

function routes(overrides: Parameters<typeof fakeApi>[0] = {}): Parameters<typeof fakeApi>[0] {
  return {
    [BASE]: { data: { domain: DOMAIN, dns: null }, meta: { dnsPending: true } },
    [`${BASE}/users?limit=50`]: { data: [ALICE, HELLO, NEWBIE, ROOT], meta: {} },
    [`${BASE}/aliases`]: {
      data: [{ email: 'sales@example.net', targets: ['alice@example.net', 'hello@example.net'] }],
      meta: {},
    },
    [`${BASE}/audit?limit=50`]: {
      data: [
        { at: '2026-12-15T02:00:00Z', actorId: 'id-hello', actorEmail: 'hello@example.net', action: 'alias.put', target: 'sales@example.net', detail: ['targets=alice@example.net'] },
        { at: '2026-12-14T02:00:00Z', byPlatform: true, action: 'domain.create', target: 'example.net', detail: ['status=ACTIVE'] },
      ],
      meta: { nextCursor: 'c2' },
    },
    [`${BASE}/audit?limit=50&cursor=c2`]: {
      data: [{ at: '2026-12-13T02:00:00Z', byPlatform: true, action: 'user.create', target: 'hello@example.net' }],
      meta: {},
    },
    ...overrides,
  }
}

function open(tab: string, role: AdminRole = 'DOMAIN_ADMIN', api = fakeApi(routes())) {
  return renderAdmin(`/admin/domains/example.net/${tab}`, role, api)
}

async function editMailbox(email: string) {
  await userEvent.click(within(await rowOf('Mailboxes', email)).getByRole('button', { name: `More actions for ${email}` }))
  await userEvent.click(await screen.findByRole('menuitem', { name: 'Edit' }))
}

async function rowOf(table: string, text: string) {
  const found = await screen.findByRole('table', { name: table })
  const row = within(found).getAllByRole('row').find((r) => r.textContent?.includes(text))
  if (!row) {
    throw new Error(`no row with ${text}`)
  }
  return row
}

afterEach(() => window.history.replaceState(null, '', '/'))

describe('Users tab', () => {
  it('lists mailboxes with role, status and storage', async () => {
    open('users')

    const alice = await rowOf('Mailboxes', 'alice@example.net')
    expect(alice).toHaveTextContent('User')
    expect(alice).toHaveTextContent('Active')
    expect(alice).toHaveTextContent('1 GiB of 5 GiB')
    expect(await rowOf('Mailboxes', 'newbie@example.net')).toHaveTextContent('Not invited')
    expect(await rowOf('Mailboxes', 'root@example.net')).toHaveTextContent('of unlimited')
  })

  it('loads the next page on request', async () => {
    const api = fakeApi(
      routes({
        [`${BASE}/users?limit=50`]: { data: [ALICE], meta: { nextCursor: 'alice' } },
        [`${BASE}/users?limit=50&cursor=alice`]: { data: [HELLO], meta: {} },
      }),
    )
    open('users', 'DOMAIN_ADMIN', api)

    await userEvent.click(await screen.findByRole('button', { name: 'Load more' }))

    expect(await rowOf('Mailboxes', 'hello@example.net')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Load more' })).not.toBeInTheDocument()
  })

  it('lets a domain admin add a mailbox, with no quota field', async () => {
    const api = open('users', 'DOMAIN_ADMIN', fakeApi(routes({ [`POST ${BASE}/users`]: { data: withPassword('sales'), meta: {} } })))

    await userEvent.click(await screen.findByRole('button', { name: 'Add mailbox' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add mailbox' })
    expect(within(dialog).queryByRole('textbox', { name: /Quota/ })).not.toBeInTheDocument()
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'Sales')
    await userEvent.selectOptions(within(dialog).getByRole('combobox', { name: 'Role' }), 'DOMAIN_ADMIN')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Add' }))

    expect(api.send).toHaveBeenCalledWith('POST', `${BASE}/users`, { local: 'sales', role: 'DOMAIN_ADMIN' })
    expect(screen.queryByRole('dialog', { name: 'Add mailbox' })).not.toBeInTheDocument()
  })

  it('lets a super admin set the quota of a new mailbox', async () => {
    const api = open('users', 'SUPER_ADMIN', fakeApi(routes({ [`POST ${BASE}/users`]: { data: withPassword('big'), meta: {} } })))

    await userEvent.click(await screen.findByRole('button', { name: 'Add mailbox' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add mailbox' })
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'big')
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Quota (GiB)' }), '20')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Add' }))

    expect(api.send).toHaveBeenCalledWith('POST', `${BASE}/users`, { local: 'big', role: 'USER', quotaBytes: 20 * GIB })
  })

  it('gives focus back to Add mailbox when the dialog is cancelled', async () => {
    open('users')
    const add = await screen.findByRole('button', { name: 'Add mailbox' })

    await userEvent.click(add)
    const dialog = await screen.findByRole('dialog', { name: 'Add mailbox' })
    await userEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))

    await waitFor(() => expect(screen.queryByRole('dialog', { hidden: true })).not.toBeInTheDocument())
    expect(add).toHaveFocus()
  })

  it('refuses a mailbox name the API would refuse', async () => {
    const api = open('users')

    await userEvent.click(await screen.findByRole('button', { name: 'Add mailbox' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add mailbox' })
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'two words')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Add' }))

    expect(within(dialog).getByText(/Use lowercase letters and digits/)).toBeInTheDocument()
    expect(api.send).not.toHaveBeenCalled()
  })

  it('explains a failed invite: the mailbox exists and Invite finishes it', async () => {
    const failed = new ApiError(502, 'invite_failed', 'The mail service is not available. Try again later.')
    open('users', 'DOMAIN_ADMIN', fakeApi(routes({ [`POST ${BASE}/users`]: failed })))

    await userEvent.click(await screen.findByRole('button', { name: 'Add mailbox' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add mailbox' })
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'sales')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Add' }))

    expect(await screen.findByText(/sales@example.net was created, but its sign-in could not be/)).toBeInTheDocument()
    expect(screen.queryByRole('dialog', { name: 'Add mailbox' })).not.toBeInTheDocument()
    await userEvent.click(await screen.findByRole('button', { name: 'Dismiss' }))
    expect(screen.queryByText(/was created, but its sign-in could not be/)).not.toBeInTheDocument()
  })

  it('invites a mailbox that has no sign-in, with the role it should have', async () => {
    const api = open('users', 'DOMAIN_ADMIN', fakeApi(routes({ [`POST ${BASE}/users/newbie/invite`]: { data: withPassword('newbie'), meta: {} } })))

    await userEvent.click(within(await rowOf('Mailboxes', 'newbie@example.net')).getByRole('button', { name: 'Invite newbie@example.net' }))
    const dialog = await screen.findByRole('dialog', { name: 'Invite newbie@example.net' })
    await userEvent.selectOptions(within(dialog).getByRole('combobox', { name: 'Role' }), 'DOMAIN_ADMIN')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create sign-in' }))

    expect(api.send).toHaveBeenCalledWith('POST', `${BASE}/users/newbie/invite`, { role: 'DOMAIN_ADMIN' })
  })

  it('changes the role and suspends a user, sending only what changed', async () => {
    const api = open('users', 'DOMAIN_ADMIN', fakeApi(routes({ [`PATCH ${BASE}/users/alice`]: { data: ALICE, meta: {} } })))

    await editMailbox('alice@example.net')
    const dialog = await screen.findByRole('dialog', { name: 'Edit alice@example.net' })
    expect(within(dialog).queryByRole('textbox', { name: /Quota/ })).not.toBeInTheDocument()
    await userEvent.selectOptions(within(dialog).getByRole('combobox', { name: 'Role' }), 'DOMAIN_ADMIN')
    await userEvent.selectOptions(within(dialog).getByRole('combobox', { name: 'Status' }), 'SUSPENDED')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(api.send).not.toHaveBeenCalled()
    const confirm = await screen.findByRole('alertdialog', { name: 'Suspend alice@example.net?' })
    await userEvent.click(within(confirm).getByRole('button', { name: 'Suspend' }))

    expect(api.send).toHaveBeenCalledWith('PATCH', `${BASE}/users/alice`, { role: 'DOMAIN_ADMIN', status: 'SUSPENDED' })
  })

  it('asks before taking admin rights away', async () => {
    const peer = user('peer', { role: 'DOMAIN_ADMIN' })
    const api = open(
      'users',
      'DOMAIN_ADMIN',
      fakeApi(routes({ [`${BASE}/users?limit=50`]: { data: [peer], meta: {} }, [`PATCH ${BASE}/users/peer`]: { data: peer, meta: {} } })),
    )

    await editMailbox('peer@example.net')
    const dialog = await screen.findByRole('dialog', { name: 'Edit peer@example.net' })
    await userEvent.selectOptions(within(dialog).getByRole('combobox', { name: 'Role' }), 'USER')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await userEvent.click(within(await screen.findByRole('alertdialog', { name: 'Make peer@example.net a user?' })).getByRole('button', { name: 'Change role' }))

    expect(api.send).toHaveBeenCalledWith('PATCH', `${BASE}/users/peer`, { role: 'USER' })
  })

  it('compares a retry with what the API now holds, after a suspension half done', async () => {
    const table = routes({ [`PATCH ${BASE}/users/alice`]: new ApiError(502, 'signout_failed', 'not available') })
    const api = open('users', 'DOMAIN_ADMIN', fakeApi(table))

    await editMailbox('alice@example.net')
    const dialog = await screen.findByRole('dialog', { name: 'Edit alice@example.net' })
    await userEvent.selectOptions(within(dialog).getByRole('combobox', { name: 'Status' }), 'SUSPENDED')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    // The suspension was stored before the sign-out failed: the list now says so.
    table[`${BASE}/users?limit=50`] = { data: [{ ...ALICE, status: 'SUSPENDED' }, HELLO], meta: {} }
    await userEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Suspend' }))
    expect(await within(dialog).findByText(/Save again to finish/)).toBeInTheDocument()
    // The dialog is still open, so the table behind it is hidden from screen readers.
    const behind = await screen.findByRole('table', { name: 'Mailboxes', hidden: true })
    await waitFor(() => expect(behind).toHaveTextContent('Suspended'))

    await userEvent.selectOptions(await within(dialog).findByRole('combobox', { name: 'Status' }), 'ACTIVE')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(api.send).toHaveBeenLastCalledWith('PATCH', `${BASE}/users/alice`, { status: 'ACTIVE' })
  })

  it('treats a quota typed differently but meaning the same as unchanged', async () => {
    const api = open('users', 'SUPER_ADMIN')

    await editMailbox('alice@example.net')
    const dialog = await screen.findByRole('dialog', { name: 'Edit alice@example.net' })
    const quota = within(dialog).getByRole('textbox', { name: 'Quota (GiB)' })
    await userEvent.clear(quota)
    await userEvent.type(quota, '5.0')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(api.send).not.toHaveBeenCalled()
  })

  it('closes without a request when nothing changed', async () => {
    const api = open('users', 'SUPER_ADMIN')

    await editMailbox('alice@example.net')
    const dialog = await screen.findByRole('dialog', { name: 'Edit alice@example.net' })
    expect(within(dialog).getByRole('textbox', { name: 'Quota (GiB)' })).toHaveValue('5')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(api.send).not.toHaveBeenCalled()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('lets a super admin change only the quota of a super admin mailbox', async () => {
    const api = open('users', 'SUPER_ADMIN', fakeApi(routes({ [`PATCH ${BASE}/users/root`]: { data: ROOT, meta: {} } })))

    await editMailbox('root@example.net')
    const dialog = await screen.findByRole('dialog', { name: 'Edit root@example.net' })
    expect(within(dialog).queryByRole('combobox', { name: 'Role' })).not.toBeInTheDocument()
    const quota = within(dialog).getByRole('textbox', { name: 'Quota (GiB)' })
    await userEvent.clear(quota)
    await userEvent.type(quota, '50')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(api.send).toHaveBeenCalledWith('PATCH', `${BASE}/users/root`, { quotaBytes: 50 * GIB })
  })

  it('offers a domain admin no edit of themselves or of a super admin', async () => {
    open('users', 'DOMAIN_ADMIN')

    expect(within(await rowOf('Mailboxes', 'hello@example.net')).queryByRole('button', { name: /Edit/ })).not.toBeInTheDocument()
    expect(within(await rowOf('Mailboxes', 'root@example.net')).queryByRole('button', { name: /Edit/ })).not.toBeInTheDocument()
  })

  it('offers no changes on a suspended domain, and says why', async () => {
    const suspended = { data: { domain: { ...DOMAIN, status: 'SUSPENDED' }, dns: null }, meta: { dnsPending: true } }
    open('users', 'SUPER_ADMIN', fakeApi(routes({ [BASE]: suspended })))

    expect(await screen.findByText(/Lift the suspension to change mailboxes and aliases/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add mailbox' })).not.toBeInTheDocument()
    expect(within(await rowOf('Mailboxes', 'alice@example.net')).queryByRole('button', { name: /Edit/ })).not.toBeInTheDocument()
  })
})

describe('Users tab on a narrow screen', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('puts what is known of a mailbox under its address, so that its actions stay in reach', async () => {
    fakeScreen({ narrow: true })
    open('users')

    const row = await rowOf('Mailboxes', 'alice@example.net')
    expect(screen.queryByRole('columnheader', { name: 'Storage' })).not.toBeInTheDocument()
    expect(within(row).getAllByRole('cell')).toHaveLength(2)
    expect(row).toHaveTextContent('Active')
    expect(within(row).getByRole('button', { name: 'More actions for alice@example.net' })).toBeInTheDocument()
  })
})

describe('Admin tables on a narrow screen', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('keeps Invite under the address, where there is room for it', async () => {
    fakeScreen({ narrow: true })
    open('users')

    const [address] = within(await rowOf('Mailboxes', 'newbie@example.net')).getAllByRole('cell')
    expect(within(address!).getByRole('button', { name: 'Invite newbie@example.net' })).toBeInTheDocument()
  })

  it('names what each line of a stacked row is', async () => {
    fakeScreen({ narrow: true })
    open('audit')

    const cells = within(await rowOf('Audit log', 'alias.put')).getAllByRole('cell')
    expect(cells.map((cell) => cell.getAttribute('data-label'))).toEqual(['When', 'Who', 'Action', 'Target', 'Details'])
  })
})

describe('Aliases tab', () => {
  it('lists aliases with their targets', async () => {
    open('aliases')

    const row = await rowOf('Aliases', 'sales@example.net')
    expect(row).toHaveTextContent('alice@example.net')
    expect(row).toHaveTextContent('hello@example.net')
  })

  it('adds an alias with targets one per line', async () => {
    const api = open('aliases', 'DOMAIN_ADMIN', fakeApi(routes({ [`PUT ${BASE}/aliases/info`]: { data: { email: 'info@example.net', targets: [] }, meta: {} } })))

    await userEvent.click(await screen.findByRole('button', { name: 'Add alias' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add alias' })
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'info')
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Forward to' }), 'Alice@example.net{Enter}hello@example.net, alice@example.net')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(api.send).toHaveBeenCalledWith('PUT', `${BASE}/aliases/info`, { targets: ['alice@example.net', 'hello@example.net'] })
  })

  it('edits the targets of an alias, its name fixed', async () => {
    const api = open('aliases', 'DOMAIN_ADMIN', fakeApi(routes({ [`PUT ${BASE}/aliases/sales`]: { data: { email: 'sales@example.net', targets: [] }, meta: {} } })))

    await userEvent.click(within(await rowOf('Aliases', 'sales@example.net')).getByRole('button', { name: 'Edit sales@example.net' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit sales@example.net' })
    expect(within(dialog).getByRole('textbox', { name: 'Name' })).toBeDisabled()
    const targets = within(dialog).getByRole('textbox', { name: 'Forward to' })
    expect(targets).toHaveValue('alice@example.net\nhello@example.net')
    await userEvent.clear(targets)
    await userEvent.type(targets, 'alice@example.net')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(api.send).toHaveBeenCalledWith('PUT', `${BASE}/aliases/sales`, { targets: ['alice@example.net'] })
  })

  it('refuses a domain admin a target on another domain before asking the API', async () => {
    const api = open('aliases')

    await userEvent.click(await screen.findByRole('button', { name: 'Add alias' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add alias' })
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'out')
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Forward to' }), 'someone@elsewhere.example')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(within(dialog).getByText('Only a super admin can forward to another domain: someone@elsewhere.example')).toBeInTheDocument()
    expect(api.send).not.toHaveBeenCalled()
  })

  it('lets a super admin forward to another domain', async () => {
    const api = open('aliases', 'SUPER_ADMIN', fakeApi(routes({ [`PUT ${BASE}/aliases/out`]: { data: { email: 'out@example.net', targets: [] }, meta: {} } })))

    await userEvent.click(await screen.findByRole('button', { name: 'Add alias' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add alias' })
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'out')
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Forward to' }), 'someone@elsewhere.example')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(api.send).toHaveBeenCalledWith('PUT', `${BASE}/aliases/out`, { targets: ['someone@elsewhere.example'] })
  })

  it('shows why the API refused an alias', async () => {
    const taken = new ApiError(409, 'address_taken', 'the address is already in use')
    open('aliases', 'DOMAIN_ADMIN', fakeApi(routes({ [`PUT ${BASE}/aliases/alice`]: taken })))

    await userEvent.click(await screen.findByRole('button', { name: 'Add alias' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add alias' })
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'alice')
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Forward to' }), 'hello@example.net')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(await within(dialog).findByText('This address is already in use.')).toBeInTheDocument()
  })

  it('offers no alias changes on a suspended domain', async () => {
    const suspended = { data: { domain: { ...DOMAIN, status: 'SUSPENDED' }, dns: null }, meta: { dnsPending: true } }
    open('aliases', 'DOMAIN_ADMIN', fakeApi(routes({ [BASE]: suspended })))

    expect(await screen.findByText(/Lift the suspension/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add alias' })).not.toBeInTheDocument()
    expect(within(await rowOf('Aliases', 'sales@example.net')).queryByRole('button', { name: /Delete/ })).not.toBeInTheDocument()
  })

  it('keeps an alias when the delete is cancelled', async () => {
    const api = open('aliases')

    await userEvent.click(within(await rowOf('Aliases', 'sales@example.net')).getByRole('button', { name: 'Delete sales@example.net' }))
    await userEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Cancel' }))

    expect(api.send).not.toHaveBeenCalled()
  })

  it('names the alias a failed delete left, until dismissed', async () => {
    const gone = new ApiError(404, 'not_found', 'no such alias, or the domain is not hosted or is suspended')
    open('aliases', 'DOMAIN_ADMIN', fakeApi(routes({ [`DELETE ${BASE}/aliases/sales`]: gone })))

    await userEvent.click(within(await rowOf('Aliases', 'sales@example.net')).getByRole('button', { name: 'Delete sales@example.net' }))
    await userEvent.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }))

    expect(await screen.findByText(/sales@example.net was not deleted. It is no longer there/)).toBeInTheDocument()
    await userEvent.click(await screen.findByRole('button', { name: 'Dismiss' }))
    expect(screen.queryByText(/was not deleted/)).not.toBeInTheDocument()
  })

  it('deletes an alias after asking', async () => {
    const api = open('aliases', 'DOMAIN_ADMIN', fakeApi(routes({ [`DELETE ${BASE}/aliases/sales`]: { data: undefined, meta: {} } })))

    await userEvent.click(within(await rowOf('Aliases', 'sales@example.net')).getByRole('button', { name: 'Delete sales@example.net' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete sales@example.net?' })
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete' }))

    expect(api.send).toHaveBeenCalledWith('DELETE', `${BASE}/aliases/sales`)
  })
})

describe('Audit tab', () => {
  it('lists the changes, newest first, and loads older ones', async () => {
    open('audit')

    const recent = await rowOf('Audit log', 'alias.put')
    expect(recent).toHaveTextContent('hello@example.net')
    expect(recent).toHaveTextContent('sales@example.net')
    expect(recent).toHaveTextContent('targets=alice@example.net')
    expect(await rowOf('Audit log', 'domain.create')).toHaveTextContent('Platform')

    await userEvent.click(screen.getByRole('button', { name: 'Load more' }))

    expect(await rowOf('Audit log', 'user.create')).toBeInTheDocument()
  })

  it('sets apart an unknown actor and shows hidden characters', async () => {
    const entries = {
      data: [{ at: '2026-12-15T02:00:00Z', actorId: 'abcdef123456', action: 'alias.put', target: 'evil\u202Etxt.exe@example.net' }],
      meta: {},
    }
    open('audit', 'DOMAIN_ADMIN', fakeApi(routes({ [`${BASE}/audit?limit=50`]: entries })))

    const row = await rowOf('Audit log', 'alias.put')
    expect(within(row).getByText('Unknown (…123456)').tagName).toBe('EM')
    expect(row).toHaveTextContent('evil\uFFFDtxt.exe@example.net')
  })
})
