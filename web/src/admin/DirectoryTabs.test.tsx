import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it } from 'vitest'
import { ApiError } from '../api/client'
import { fakeApi } from '../test/fakes'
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
    const api = open('users', 'DOMAIN_ADMIN', fakeApi(routes({ [`POST ${BASE}/users`]: { data: user('sales'), meta: {} } })))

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
    const api = open('users', 'SUPER_ADMIN', fakeApi(routes({ [`POST ${BASE}/users`]: { data: user('big'), meta: {} } })))

    await userEvent.click(await screen.findByRole('button', { name: 'Add mailbox' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add mailbox' })
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'big')
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Quota (GiB)' }), '20')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Add' }))

    expect(api.send).toHaveBeenCalledWith('POST', `${BASE}/users`, { local: 'big', role: 'USER', quotaBytes: 20 * GIB })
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

    expect(await within(dialog).findByText(/Use Invite to try again/)).toBeInTheDocument()
  })

  it('invites a mailbox that has no sign-in', async () => {
    const api = open('users', 'DOMAIN_ADMIN', fakeApi(routes({ [`POST ${BASE}/users/newbie/invite`]: { data: user('newbie'), meta: {} } })))

    await userEvent.click(within(await rowOf('Mailboxes', 'newbie@example.net')).getByRole('button', { name: 'Invite newbie@example.net' }))

    expect(api.send).toHaveBeenCalledWith('POST', `${BASE}/users/newbie/invite`, {})
  })

  it('changes the role and suspends a user, sending only what changed', async () => {
    const api = open('users', 'DOMAIN_ADMIN', fakeApi(routes({ [`PATCH ${BASE}/users/alice`]: { data: ALICE, meta: {} } })))

    await userEvent.click(within(await rowOf('Mailboxes', 'alice@example.net')).getByRole('button', { name: 'Edit alice@example.net' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit alice@example.net' })
    expect(within(dialog).queryByRole('textbox', { name: /Quota/ })).not.toBeInTheDocument()
    await userEvent.selectOptions(within(dialog).getByRole('combobox', { name: 'Role' }), 'DOMAIN_ADMIN')
    await userEvent.selectOptions(within(dialog).getByRole('combobox', { name: 'Status' }), 'SUSPENDED')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(api.send).toHaveBeenCalledWith('PATCH', `${BASE}/users/alice`, { role: 'DOMAIN_ADMIN', status: 'SUSPENDED' })
  })

  it('closes without a request when nothing changed', async () => {
    const api = open('users', 'SUPER_ADMIN')

    await userEvent.click(within(await rowOf('Mailboxes', 'alice@example.net')).getByRole('button', { name: 'Edit alice@example.net' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit alice@example.net' })
    expect(within(dialog).getByRole('textbox', { name: 'Quota (GiB)' })).toHaveValue('5')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(api.send).not.toHaveBeenCalled()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('lets a super admin change only the quota of a super admin mailbox', async () => {
    const api = open('users', 'SUPER_ADMIN', fakeApi(routes({ [`PATCH ${BASE}/users/root`]: { data: ROOT, meta: {} } })))

    await userEvent.click(within(await rowOf('Mailboxes', 'root@example.net')).getByRole('button', { name: 'Edit root@example.net' }))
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
    const taken = new ApiError(409, 'conflict', 'the address is already in use')
    open('aliases', 'DOMAIN_ADMIN', fakeApi(routes({ [`PUT ${BASE}/aliases/alice`]: taken })))

    await userEvent.click(await screen.findByRole('button', { name: 'Add alias' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add alias' })
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'alice')
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Forward to' }), 'hello@example.net')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(await within(dialog).findByText('the address is already in use')).toBeInTheDocument()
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
})
