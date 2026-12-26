import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/client'
import { fakeApi } from '../test/fakes'
import { renderAdmin } from './testUtils'
import type { AdminRole, DomainSummary } from './types'

const saveTextFile = vi.hoisted(() => vi.fn())
vi.mock('../browser', () => ({ saveTextFile }))

const ACTIVE: DomainSummary = { name: 'example.net', status: 'ACTIVE', type: 'PRIMARY', catchAll: 'hello@example.net' }
const PENDING: DomainSummary = { name: 'new.example', status: 'PENDING_DNS', type: 'PRIMARY' }
const PAUSED: DomainSummary = { name: 'example.net', status: 'ACTIVE', type: 'PRIMARY', sendingPaused: true }
const SUSPENDED: DomainSummary = { name: 'example.net', status: 'SUSPENDED', type: 'PRIMARY' }

const DNS = {
  records: [
    { type: 'MX', name: 'example.net', value: 'inbound-smtp.ap-southeast-1.amazonaws.com', priority: 10, purpose: 'inbound' },
    { type: 'CNAME', name: 'tok1._domainkey.example.net', value: 'tok1.dkim.amazonses.com', purpose: 'dkim' },
  ],
  bind: '$ORIGIN example.net.\nexample.net. 3600 IN MX 10 inbound-smtp.ap-southeast-1.amazonaws.com.\n',
}

function detail(domain: DomainSummary, dns: typeof DNS | null = DNS) {
  return { data: { domain, dns }, meta: dns ? {} : { dnsPending: true } }
}

function routes(overrides: Parameters<typeof fakeApi>[0] = {}): Parameters<typeof fakeApi>[0] {
  return {
    '/api/admin/domains': { data: [ACTIVE, PENDING], meta: {} },
    '/api/admin/domains/example.net': detail(ACTIVE),
    '/api/admin/domains/new.example': detail(PENDING, null),
    ...overrides,
  }
}

function renderAt(path: string, role: AdminRole = 'SUPER_ADMIN', api = fakeApi(routes())) {
  return renderAdmin(path, role, api)
}

afterEach(() => {
  localStorage.removeItem('aws-serverless-mail.language')
  window.history.replaceState(null, '', '/')
  vi.restoreAllMocks()
})

describe('AdminPage: domains', () => {
  afterEach(() => saveTextFile.mockReset())

  it('lists the domains with their status, each linking to its page', async () => {
    renderAt('/admin')

    const table = await screen.findByRole('table', { name: 'Domains' })
    const link = await within(table).findByRole('link', { name: 'example.net' })
    expect(link).toHaveAttribute('href', '/admin/domains/example.net')
    const rows = within(table).getAllByRole('row')
    expect(rows[1]).toHaveTextContent('Active')
    expect(rows[1]).toHaveTextContent('hello@example.net')
    expect(rows[2]).toHaveTextContent('Waiting for DNS')
  })

  it('speaks Thai when Thai is chosen', async () => {
    localStorage.setItem('aws-serverless-mail.language', 'th')
    try {
      renderAt('/admin')

      const table = await screen.findByRole('table', { name: 'โดเมน' })
      expect(within(table).getByRole('columnheader', { name: 'สถานะ' })).toBeInTheDocument()
      expect(within(table).getByText('ใช้งานอยู่')).toBeInTheDocument()
      expect(within(table).getByText('รอตั้งค่า DNS')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'เพิ่มโดเมน' })).toBeInTheDocument()
    } finally {
      localStorage.removeItem('aws-serverless-mail.language')
    }
  })

  it('opens a domain from the list', async () => {
    renderAt('/admin')

    await userEvent.click(await screen.findByRole('link', { name: 'example.net' }))

    expect(window.location.pathname).toBe('/admin/domains/example.net')
    expect(await screen.findByRole('heading', { name: 'example.net' })).toBeInTheDocument()
  })

  it('opens the tab a link names', async () => {
    renderAt('/admin/domains/example.net/audit')

    expect(await screen.findByRole('tab', { name: 'Audit log' })).toHaveAttribute('aria-selected', 'true')
  })

  it('lets only a super admin add a domain', async () => {
    renderAt('/admin', 'DOMAIN_ADMIN')

    await screen.findByRole('table', { name: 'Domains' })
    expect(screen.queryByRole('button', { name: 'Add domain' })).not.toBeInTheDocument()
  })

  it('adds a domain and opens it', async () => {
    const api = renderAt('/admin', 'SUPER_ADMIN', fakeApi(routes({ 'POST /api/admin/domains': detail(PENDING, DNS) })))

    await userEvent.click(await screen.findByRole('button', { name: 'Add domain' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add domain' })
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Domain name' }), ' New.Example. ')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Add' }))

    expect(api.send).toHaveBeenCalledWith('POST', '/api/admin/domains', { name: 'new.example' })
    expect(await screen.findByRole('heading', { name: 'new.example' })).toBeInTheDocument()
    expect(window.location.pathname).toBe('/admin/domains/new.example/dns')
  })

  it('refuses a name that is not a domain before asking the API', async () => {
    const api = renderAt('/admin')

    await userEvent.click(await screen.findByRole('button', { name: 'Add domain' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add domain' })
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Domain name' }), 'not a domain')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Add' }))

    expect(within(dialog).getByText('Enter a domain name, such as example.com.')).toBeInTheDocument()
    expect(api.send).not.toHaveBeenCalled()
  })

  it('shows why the API refused a new domain, and keeps the dialog open', async () => {
    const refused = new ApiError(409, 'identity_exists', 'SES has an identity for this domain that this platform did not create')
    renderAt('/admin', 'SUPER_ADMIN', fakeApi(routes({ 'POST /api/admin/domains': refused })))

    await userEvent.click(await screen.findByRole('button', { name: 'Add domain' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add domain' })
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Domain name' }), 'taken.example')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Add' }))

    expect(await within(dialog).findByText(/did not create/)).toBeInTheDocument()
  })

  it('explains an unknown domain', async () => {
    renderAt('/admin/domains/gone.example')

    expect(await screen.findByText(/It is no longer there/)).toBeInTheDocument()
  })
})

describe('AdminPage: finding the way', () => {
  it('leads from the overview to the everyday places', async () => {
    renderAt('/admin/domains/example.net')

    const link = await screen.findByRole('link', { name: 'Mailboxes' })
    expect(link).toHaveAccessibleDescription('Add people, invite them and reset sign-ins.')
    await userEvent.click(link)

    expect(window.location.pathname).toBe('/admin/domains/example.net/users')
  })

  it('goes from the list straight to the mailboxes of a domain', async () => {
    renderAt('/admin')

    await userEvent.click(await screen.findByRole('link', { name: 'Mailboxes of example.net' }))

    expect(window.location.pathname).toBe('/admin/domains/example.net/users')
  })

  it('switches to the same page of another domain', async () => {
    renderAt('/admin/domains/example.net/dns')

    await userEvent.click(await screen.findByRole('button', { name: 'Switch domain' }))
    await userEvent.click(await screen.findByRole('menuitemradio', { name: 'new.example' }))

    expect(window.location.pathname).toBe('/admin/domains/new.example/dns')
  })
})

describe('AdminPage: domain status', () => {
  it('suspends an active domain after asking', async () => {
    const api = renderAt(
      '/admin/domains/example.net/settings',
      'SUPER_ADMIN',
      fakeApi(routes({ 'PATCH /api/admin/domains/example.net': detail(SUSPENDED) })),
    )

    await userEvent.click(await screen.findByRole('button', { name: 'Suspend' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Suspend example.net?' })
    await userEvent.click(within(dialog).getByRole('button', { name: 'Suspend' }))

    expect(api.send).toHaveBeenCalledWith('PATCH', '/api/admin/domains/example.net', { status: 'SUSPENDED' })
    expect(await screen.findByRole('button', { name: 'Lift suspension' })).toBeInTheDocument()
  })

  it('shows when sending is paused, and lets a super admin resume it', async () => {
    const api = renderAt(
      '/admin/domains/example.net',
      'SUPER_ADMIN',
      fakeApi(routes({ '/api/admin/domains/example.net': detail(PAUSED), 'PATCH /api/admin/domains/example.net': detail(ACTIVE) })),
    )

    expect(await screen.findByText(/Sending is paused for this domain/)).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Resume sending' }))

    expect(api.send).toHaveBeenCalledWith('PATCH', '/api/admin/domains/example.net', { sendingPaused: false })
    await waitFor(() => expect(screen.queryByText(/Sending is paused for this domain/)).not.toBeInTheDocument())
  })

  it('tells a domain admin that sending is paused, without a button they may not use', async () => {
    renderAt('/admin/domains/example.net', 'DOMAIN_ADMIN', fakeApi(routes({ '/api/admin/domains/example.net': detail(PAUSED) })))

    expect(await screen.findByText(/Sending is paused for this domain/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Resume sending' })).not.toBeInTheDocument()
  })

  it('marks a paused domain in the list', async () => {
    renderAt('/admin', 'SUPER_ADMIN', fakeApi(routes({ '/api/admin/domains': { data: [PAUSED], meta: {} } })))

    expect(await screen.findByText('Sending paused')).toBeInTheDocument()
  })

  it('activates a pending domain, and says why when SES has not verified it', async () => {
    const notVerified = new ApiError(409, 'not_verified', "SES has not verified the domain's DKIM records yet")
    const api = renderAt(
      '/admin/domains/new.example',
      'SUPER_ADMIN',
      fakeApi(routes({ 'PATCH /api/admin/domains/new.example': notVerified })),
    )

    await userEvent.click(await screen.findByRole('button', { name: 'Activate' }))

    expect(api.send).toHaveBeenCalledWith('PATCH', '/api/admin/domains/new.example', { status: 'ACTIVE' })
    expect(await screen.findByText(/has not verified/)).toBeInTheDocument()
  })

  it('checks a failed domain again', async () => {
    const failed: DomainSummary = { ...PENDING, status: 'FAILED' }
    const api = renderAt(
      '/admin/domains/new.example',
      'SUPER_ADMIN',
      fakeApi(routes({ '/api/admin/domains/new.example': detail(failed, null), 'PATCH /api/admin/domains/new.example': detail({ ...PENDING, status: 'VERIFYING' }, null) })),
    )

    await userEvent.click(await screen.findByRole('button', { name: 'Check again' }))

    expect(api.send).toHaveBeenCalledWith('PATCH', '/api/admin/domains/new.example', { status: 'VERIFYING' })
    expect(await screen.findByRole('button', { name: 'Activate' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Check again' })).not.toBeInTheDocument()
  })

  it('says a domain being set up is checked by itself', async () => {
    renderAt('/admin/domains/new.example')

    expect(await screen.findByText(/checked every 5 minutes/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Check again' })).not.toBeInTheDocument()
  })

  it('shows a domain admin the status but no way to change it', async () => {
    renderAt('/admin/domains/example.net', 'DOMAIN_ADMIN')

    // The page's header names the status too; this is the section about it.
    const status = await screen.findByRole('region', { name: 'Status' })
    expect(within(status).getByText('Active')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Suspend' })).not.toBeInTheDocument()
  })
})

describe('AdminPage: deleting a domain', () => {
  const openDialog = async () => {
    await userEvent.click(await screen.findByRole('button', { name: 'Delete domain' }))
    return screen.findByRole('dialog', { name: 'Delete new.example?' })
  }

  it('deletes a domain once its name is typed, and goes back to a list without it', async () => {
    const answers = { ...routes() }
    const api = fakeApi(answers)
    api.send.mockImplementationOnce(async () => {
      answers['/api/admin/domains'] = { data: [ACTIVE], meta: {} }
      delete answers['/api/admin/domains/new.example']
      return { data: undefined, meta: {} }
    })
    renderAt('/admin/domains/new.example/settings', 'SUPER_ADMIN', api)

    const dialog = await openDialog()
    expect(dialog).toHaveTextContent('This cannot be undone.')
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Type new.example to confirm' }), ' New.Example ')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete domain' }))

    const table = await screen.findByRole('table', { name: 'Domains' })
    expect(window.location.pathname).toBe('/admin')
    expect(api.send).toHaveBeenCalledWith('DELETE', '/api/admin/domains/new.example')
    expect(within(table).queryByRole('link', { name: 'new.example' })).not.toBeInTheDocument()
    expect(await within(table).findByRole('link', { name: 'example.net' })).toBeInTheDocument()
    // The page that is closing does not ask for the domain again.
    expect(api.get.mock.calls.filter(([path]) => path === '/api/admin/domains/new.example')).toHaveLength(1)
  })

  it('asks nothing of the API until the name matches', async () => {
    const api = fakeApi(routes())
    renderAt('/admin/domains/new.example/settings', 'SUPER_ADMIN', api)

    const dialog = await openDialog()
    await userEvent.type(within(dialog).getByRole('textbox'), 'example.net')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete domain' }))

    expect(within(dialog).getByText('That is not the name of this domain.')).toBeInTheDocument()
    expect(api.send).not.toHaveBeenCalled()
    await userEvent.clear(within(dialog).getByRole('textbox'))
    expect(within(dialog).queryByText('That is not the name of this domain.')).not.toBeInTheDocument()
  })

  it('says why a domain in use stays, and keeps the dialog open', async () => {
    const api = fakeApi(routes({ 'DELETE /api/admin/domains/new.example': new ApiError(409, 'domain_in_use', 'in use') }))
    renderAt('/admin/domains/new.example/settings', 'SUPER_ADMIN', api)

    const dialog = await openDialog()
    await userEvent.type(within(dialog).getByRole('textbox'), 'new.example')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete domain' }))

    expect(await within(dialog).findByText(/This domain still has mailboxes or aliases/)).toBeInTheDocument()
    expect(window.location.pathname).toBe('/admin/domains/new.example/settings')
  })

  it('is not offered to a domain admin', async () => {
    renderAt('/admin/domains/example.net/settings', 'DOMAIN_ADMIN')

    expect(await screen.findByRole('heading', { name: 'Catch-all' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Delete domain' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Suspend' })).not.toBeInTheDocument()
  })
})

describe('AdminPage: catch-all', () => {
  it('changes the catch-all', async () => {
    const changed = { ...ACTIVE, catchAll: 'sales@example.net' }
    const api = renderAt(
      '/admin/domains/example.net/settings',
      'DOMAIN_ADMIN',
      fakeApi(routes({ 'PATCH /api/admin/domains/example.net': detail(changed) })),
    )

    await userEvent.click(await screen.findByRole('button', { name: 'Change catch-all' }))
    const dialog = await screen.findByRole('dialog', { name: 'Catch-all address' })
    const input = within(dialog).getByRole('textbox', { name: 'Address' })
    expect(input).toHaveValue('hello@example.net')
    await userEvent.clear(input)
    await userEvent.type(input, 'Sales@example.net')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(api.send).toHaveBeenCalledWith('PATCH', '/api/admin/domains/example.net', { catchAll: 'sales@example.net' })
    expect(await screen.findByText('sales@example.net')).toBeInTheDocument()
  })

  it('removes the catch-all when the address is left empty', async () => {
    const api = renderAt(
      '/admin/domains/example.net/settings',
      'DOMAIN_ADMIN',
      fakeApi(routes({ 'PATCH /api/admin/domains/example.net': detail({ ...ACTIVE, catchAll: undefined }) })),
    )

    await userEvent.click(await screen.findByRole('button', { name: 'Change catch-all' }))
    const dialog = await screen.findByRole('dialog', { name: 'Catch-all address' })
    await userEvent.clear(within(dialog).getByRole('textbox', { name: 'Address' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(api.send).toHaveBeenCalledWith('PATCH', '/api/admin/domains/example.net', { catchAll: '' })
  })

  it('refuses an address on another domain before asking the API', async () => {
    const api = renderAt('/admin/domains/example.net/settings', 'DOMAIN_ADMIN')

    await userEvent.click(await screen.findByRole('button', { name: 'Change catch-all' }))
    const dialog = await screen.findByRole('dialog', { name: 'Catch-all address' })
    const input = within(dialog).getByRole('textbox', { name: 'Address' })
    await userEvent.clear(input)
    await userEvent.type(input, 'someone@elsewhere.example')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(within(dialog).getByText('Enter an address on example.net, or leave it empty.')).toBeInTheDocument()
    expect(api.send).not.toHaveBeenCalled()
  })

  it('does not let a domain admin change a suspended domain', async () => {
    renderAt('/admin/domains/example.net/settings', 'DOMAIN_ADMIN', fakeApi(routes({ '/api/admin/domains/example.net': detail(SUSPENDED) })))

    expect(await screen.findByRole('button', { name: 'Change catch-all' })).toBeDisabled()
  })
})

describe('AdminPage: alias domain', () => {
  it('shows the overview to a domain admin on the settings of an alias domain, which they have none of', async () => {
    const aliased: DomainSummary = { ...ACTIVE, type: 'ALIAS', aliasOf: 'other.example', catchAll: undefined }
    renderAt('/admin/domains/example.net/settings', 'DOMAIN_ADMIN', fakeApi(routes({ '/api/admin/domains/example.net': detail(aliased) })))

    const overview = await screen.findByRole('tab', { name: 'Overview' })
    expect(overview).toHaveAttribute('aria-selected', 'true')
    expect(screen.getByRole('tabpanel', { name: 'Overview' })).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'Settings' })).not.toBeInTheDocument()
  })

  it('makes a domain an alias of another hosted domain', async () => {
    const aliased: DomainSummary = { ...PENDING, type: 'ALIAS', aliasOf: 'example.net' }
    const api = renderAt('/admin/domains/new.example/settings', 'SUPER_ADMIN', fakeApi(routes({ 'PATCH /api/admin/domains/new.example': detail(aliased, null) })))

    await userEvent.click(await screen.findByRole('button', { name: 'Change alias' }))
    const dialog = await screen.findByRole('dialog', { name: 'Alias of another domain' })
    await userEvent.selectOptions(within(dialog).getByRole('combobox', { name: 'Mail to this domain goes to' }), 'example.net')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(api.send).toHaveBeenCalledWith('PATCH', '/api/admin/domains/new.example', { aliasOf: 'example.net' })
    expect(await screen.findAllByText(/Alias of example\.net/)).not.toHaveLength(0)
  })

  it('makes an alias domain primary again', async () => {
    const aliased: DomainSummary = { ...PENDING, type: 'ALIAS', aliasOf: 'example.net' }
    const api = renderAt(
      '/admin/domains/new.example/settings',
      'SUPER_ADMIN',
      fakeApi(routes({ '/api/admin/domains/new.example': detail(aliased, null), 'PATCH /api/admin/domains/new.example': detail(PENDING, null) })),
    )

    await userEvent.click(await screen.findByRole('button', { name: 'Change alias' }))
    const dialog = await screen.findByRole('dialog', { name: 'Alias of another domain' })
    const select = within(dialog).getByRole('combobox', { name: 'Mail to this domain goes to' })
    expect(select).toHaveValue('example.net')
    await userEvent.selectOptions(select, '')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(api.send).toHaveBeenCalledWith('PATCH', '/api/admin/domains/new.example', { aliasOf: '' })
  })

  it('offers only other primary domains, and says why a domain in use cannot become an alias', async () => {
    renderAt(
      '/admin/domains/example.net/settings',
      'SUPER_ADMIN',
      fakeApi(routes({ 'PATCH /api/admin/domains/example.net': new ApiError(409, 'domain_in_use', 'raw text') })),
    )

    await userEvent.click(await screen.findByRole('button', { name: 'Change alias' }))
    const dialog = await screen.findByRole('dialog', { name: 'Alias of another domain' })
    const select = within(dialog).getByRole('combobox', { name: 'Mail to this domain goes to' })
    expect(within(select).getAllByRole('option').map((o) => o.getAttribute('value'))).toEqual(['', 'new.example'])
    await userEvent.selectOptions(select, 'new.example')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(await within(dialog).findByText(/still has mailboxes or aliases/)).toBeInTheDocument()
  })

  it('gives a domain admin nothing to set on an alias domain', async () => {
    const aliased: DomainSummary = { ...ACTIVE, type: 'ALIAS', aliasOf: 'other.example', catchAll: undefined }
    renderAt('/admin/domains/example.net/settings', 'DOMAIN_ADMIN', fakeApi(routes({ '/api/admin/domains/example.net': detail(aliased) })))

    // The address of the settings shows the overview instead.
    expect(await screen.findByRole('region', { name: 'Status' })).toHaveTextContent('Alias of other.example')
    expect(screen.queryByRole('tab', { name: 'Settings' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Change alias' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Change catch-all' })).not.toBeInTheDocument()
  })

  it('gives an alias domain no catch-all', async () => {
    const aliased: DomainSummary = { ...ACTIVE, type: 'ALIAS', aliasOf: 'other.example', catchAll: undefined }
    renderAt('/admin/domains/example.net/settings', 'SUPER_ADMIN', fakeApi(routes({ '/api/admin/domains/example.net': detail(aliased) })))

    expect(await screen.findByRole('button', { name: 'Change alias' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Change catch-all' })).not.toBeInTheDocument()
  })

  it.each([
    ['users', 'Add mailbox'],
    ['aliases', 'Add alias'],
  ])('sends the %s of an alias domain to its target, with nothing to add', async (tab, add) => {
    const aliased: DomainSummary = { ...ACTIVE, type: 'ALIAS', aliasOf: 'other.example', catchAll: undefined }
    renderAt(`/admin/domains/example.net/${tab}`, 'SUPER_ADMIN', fakeApi(routes({ '/api/admin/domains/example.net': detail(aliased) })))

    const panel = await screen.findByRole('tabpanel')
    expect(await within(panel).findByText(/name@example\.net goes to name@other\.example/)).toBeInTheDocument()
    expect(within(panel).getByRole('link', { name: /other\.example/ })).toHaveAttribute('href', `/admin/domains/other.example/${tab}`)
    expect(within(panel).queryByRole('button', { name: add })).not.toBeInTheDocument()
  })
})

describe('AdminPage: DNS records', () => {
  afterEach(() => saveTextFile.mockReset())

  it('lists the records to publish, each value ready to copy', async () => {
    const user = userEvent.setup()
    renderAt('/admin/domains/example.net/dns')

    const move = within(await screen.findByRole('table', { name: 'Step 2: move the mail here' })).getAllByRole('row')
    expect(move[1]).toHaveTextContent('MX')
    expect(move[1]).toHaveTextContent('10')
    expect(move[1]).toHaveTextContent('Receives mail')
    const verify = within(screen.getByRole('table', { name: 'Step 1: verify the domain' })).getAllByRole('row')
    await user.click(within(verify[1]!).getByRole('button', { name: 'Copy value of CNAME tok1._domainkey.example.net' }))

    expect(await navigator.clipboard.readText()).toBe('tok1.dkim.amazonses.com')
    expect(await within(verify[1]!).findByRole('button', { name: /Copied/ })).toBeInTheDocument()
  })

  it('copies or downloads the whole zone as a BIND file', async () => {
    const user = userEvent.setup()
    renderAt('/admin/domains/example.net/dns')

    await user.click(await screen.findByRole('button', { name: 'Copy as BIND' }))
    expect(await navigator.clipboard.readText()).toBe(DNS.bind)

    await user.click(screen.getByRole('button', { name: 'Download BIND file' }))
    expect(saveTextFile).toHaveBeenCalledWith('example.net.zone', DNS.bind)
  })

  it('switches tabs through the URL, the panel named by its tab', async () => {
    renderAt('/admin/domains/example.net')

    await userEvent.click(await screen.findByRole('tab', { name: 'DNS records' }))

    expect(window.location.pathname).toBe('/admin/domains/example.net/dns')
    expect(await screen.findByRole('table', { name: 'Step 1: verify the domain' })).toBeInTheDocument()
    expect(screen.getByRole('tabpanel', { name: 'DNS records' })).toBeInTheDocument()
  })

  it('says so when the browser refuses to copy', async () => {
    const user = userEvent.setup()
    renderAt('/admin/domains/example.net/dns')
    const table = await screen.findByRole('table', { name: 'Step 1: verify the domain' })
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('denied'))

    await user.click(within(table).getAllByRole('button', { name: /Copy value of/ })[0]!)

    expect(await screen.findByText(/did not allow copying/)).toBeInTheDocument()
  })

  it('announces a copy, then forgets it', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
      renderAt('/admin/domains/example.net/dns')
      const table = await screen.findByRole('table', { name: 'Step 1: verify the domain' })

      await user.click(within(table).getAllByRole('button', { name: /Copy value of/ })[0]!)
      expect(await screen.findByText('Copied to the clipboard.')).toHaveAttribute('role', 'status')

      await act(() => vi.advanceTimersByTimeAsync(2000))
      expect(screen.queryByText('Copied to the clipboard.')).not.toBeInTheDocument()
      expect(within(table).queryByRole('button', { name: /Copied/ })).not.toBeInTheDocument()
    } finally {
      vi.useRealTimers()
    }
  })

  it('sets up the SES identity again when SES has not given the records yet', async () => {
    const api = renderAt(
      '/admin/domains/new.example/dns',
      'SUPER_ADMIN',
      fakeApi(routes({ 'POST /api/admin/domains/new.example/identity': detail(PENDING, DNS) })),
    )

    expect(await screen.findByText(/SES has not given this domain its DKIM records yet/)).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Set up SES identity' }))

    expect(api.send).toHaveBeenCalledWith('POST', '/api/admin/domains/new.example/identity', {})
    expect(await screen.findByRole('table', { name: 'Step 1: verify the domain' })).toBeInTheDocument()
  })

  it('says when SES still has no records after setting it up again', async () => {
    renderAt(
      '/admin/domains/new.example/dns',
      'SUPER_ADMIN',
      fakeApi(routes({ 'POST /api/admin/domains/new.example/identity': detail(PENDING, null) })),
    )

    await userEvent.click(await screen.findByRole('button', { name: 'Set up SES identity' }))

    expect(await screen.findByText(/SES still has no DKIM records/)).toBeInTheDocument()
  })

  it('does not offer a domain admin the SES set-up', async () => {
    renderAt('/admin/domains/new.example/dns', 'DOMAIN_ADMIN')

    expect(await screen.findByText(/SES has not given this domain its DKIM records yet/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Set up SES identity' })).not.toBeInTheDocument()
  })
})
