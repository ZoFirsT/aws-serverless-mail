import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/client'
import { fakeApi } from '../test/fakes'
import { renderAdmin } from './testUtils'
import type { AdminRole, DnsState, DomainStatus } from './types'

const PATH = '/api/admin/domains/new.example'
const PAGE = '/admin/domains/new.example/dns'
const STEP_1 = 'Step 1: verify the domain'
const STEP_2 = 'Step 2: move the mail here'

interface Answer {
  readonly status: DomainStatus
  readonly mx?: DnsState
  readonly spf?: DnsState
  readonly checkedAt?: string
  readonly aliasOf?: string
}

function answer({ status, mx, spf, checkedAt = '2026-12-19T09:30:00Z', aliasOf }: Answer) {
  return {
    data: {
      domain: { name: 'new.example', status, type: aliasOf ? 'ALIAS' : 'PRIMARY', aliasOf },
      dns: {
        records: [
          { type: 'MX', name: 'new.example', value: 'inbound-smtp.example', priority: 10, purpose: 'inbound', state: mx },
          { type: 'TXT', name: 'new.example', value: 'v=spf1 include:amazonses.com ~all', purpose: 'spf', state: spf },
          { type: 'CNAME', name: 'tok._domainkey.new.example', value: 'tok.dkim.amazonses.com', purpose: 'dkim', state: 'found' },
        ],
        bind: '; zone',
        checkedAt,
      },
    },
    meta: {},
  }
}

function renderPage(routes: Parameters<typeof fakeApi>[0], role: AdminRole = 'SUPER_ADMIN', path = PAGE) {
  return renderAdmin(path, role, fakeApi({ '/api/admin/domains': { data: [], meta: {} }, ...routes }))
}

beforeEach(() => vi.useFakeTimers({ shouldAdvanceTime: true }))

afterEach(() => {
  vi.useRealTimers()
  localStorage.removeItem('aws-serverless-mail.language')
  window.history.replaceState(null, '', '/')
})

const user = () => userEvent.setup({ advanceTimers: vi.advanceTimersByTime })

describe('DNS records of a domain being set up', () => {
  it('shows what was found of each record, and keeps the MX record for the last step', async () => {
    renderPage({ [PATH]: answer({ status: 'VERIFYING', mx: 'different', spf: 'duplicate' }) })

    expect(await screen.findByText('1 of 2 records found')).toBeInTheDocument()
    expect(screen.getByText(/becomes active by itself/)).toBeInTheDocument()
    expect(screen.getByText(/Last checked 19 Dec 2026/)).toBeInTheDocument()
    const verify = within(screen.getByRole('table', { name: STEP_1 })).getAllByRole('row')
    expect(verify).toHaveLength(3)
    expect(verify[1]).toHaveTextContent('Merge them into one')
    expect(verify[2]).toHaveTextContent('Found')
    const move = within(screen.getByRole('table', { name: STEP_2 })).getAllByRole('row')
    expect(move).toHaveLength(2)
    expect(move[1]).toHaveTextContent('Points elsewhere')
    expect(screen.getByText(/returned to its sender/)).toBeInTheDocument()
    expect(screen.getByText(/needs a mailbox or an alias on new\.example/)).toBeInTheDocument()
    expect(screen.getByText(/file leaves out the MX record/)).toBeInTheDocument()
    expect(screen.getByText(/Leave the MX records the domain has/)).toBeInTheDocument()
  })

  it('looks again every 30 seconds, and says when the mail can move', async () => {
    const api = renderPage({ [PATH]: answer({ status: 'VERIFYING', mx: 'different', spf: 'missing' }) })
    await screen.findByText('1 of 2 records found')
    const before = api.get.mock.calls.filter(([path]) => path === PATH).length
    api.get.mockImplementation(async () => answer({ status: 'ACTIVE', mx: 'different', spf: 'found' }))

    await act(() => vi.advanceTimersByTimeAsync(30_000))

    expect(await screen.findByText(/can take its mail/)).toBeInTheDocument()
    expect(screen.getByText('Active')).toBeInTheDocument()
    expect(screen.queryByText(/Leave the MX records the domain has/)).not.toBeInTheDocument()
    expect(screen.queryByText(/file leaves out the MX record/)).not.toBeInTheDocument()
    expect(api.get.mock.calls.filter(([path]) => path === PATH).length).toBeGreaterThan(before)
  })

  it('stops looking once everything is in place', async () => {
    const api = renderPage({ [PATH]: answer({ status: 'ACTIVE', mx: 'found', spf: 'found' }) })
    await screen.findByText('All DNS records are in place')
    const before = api.get.mock.calls.length

    await act(() => vi.advanceTimersByTimeAsync(120_000))

    expect(api.get.mock.calls).toHaveLength(before)
  })

  it('keeps the page when looking again fails, and says that it may be out of date', async () => {
    const api = renderPage({ [PATH]: answer({ status: 'VERIFYING', mx: 'missing', spf: 'missing' }) })
    await screen.findByText('1 of 2 records found')
    api.get.mockRejectedValue(new ApiError(404, 'not_found', 'raw text'))

    await act(() => vi.advanceTimersByTimeAsync(31_000))

    expect(await screen.findByText(/may be out of date/)).toBeInTheDocument()
    expect(screen.getByRole('table', { name: STEP_1 })).toBeInTheDocument()
    api.get.mockImplementation(async () => answer({ status: 'ACTIVE', mx: 'found', spf: 'found' }))
    await user().click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByText('All DNS records are in place')).toBeInTheDocument()
    expect(screen.queryByText(/may be out of date/)).not.toBeInTheDocument()
  })

  it('names the domain whose mailboxes take the mail of an alias domain', async () => {
    renderPage({ [PATH]: answer({ status: 'ACTIVE', mx: 'different', spf: 'found', aliasOf: 'main.example' }) })

    expect(await screen.findByText(/needs a mailbox or an alias on main\.example/)).toBeInTheDocument()
  })

  it('does not tell anybody to move the mail of a suspended domain', async () => {
    renderPage({ [PATH]: answer({ status: 'SUSPENDED', mx: 'different', spf: 'found' }) })

    expect(await screen.findByText(/The domain is suspended/)).toBeInTheDocument()
    expect(screen.queryByText(/Put this record in place/)).not.toBeInTheDocument()
    expect(screen.getByText(/file leaves out the MX record/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Check now' })).not.toBeInTheDocument()
  })

  it('asks for no more once the mail comes here', async () => {
    renderPage({ [PATH]: answer({ status: 'ACTIVE', mx: 'found', spf: 'found' }) })

    expect(await screen.findByText(/Keep the old mail service/)).toBeInTheDocument()
    expect(screen.queryByText(/Put this record in place/)).not.toBeInTheDocument()
  })

  it('names the records an active domain has lost', async () => {
    renderPage({ [PATH]: answer({ status: 'ACTIVE', mx: 'found', spf: 'missing' }) })

    expect(await screen.findByText('1 of 2 records found')).toBeInTheDocument()
    expect(screen.getByText(/some of its records are missing or wrong/)).toBeInTheDocument()
  })
})

describe('Check now', () => {
  it('checks at once, then waits 30 seconds before it can be used again', async () => {
    const api = renderPage(
      {
        [PATH]: answer({ status: 'PENDING_DNS', mx: 'missing', spf: 'missing' }),
        [`POST ${PATH}/check`]: answer({ status: 'ACTIVE', mx: 'missing', spf: 'found' }),
      },
      'DOMAIN_ADMIN',
    )

    const status = (await screen.findByText(/becomes active by itself/)).closest('[role="status"]')
    await user().click(screen.getByRole('button', { name: 'Check now' }))

    expect(api.send).toHaveBeenCalledWith('POST', `${PATH}/check`, {})
    expect(await screen.findByText(/can take its mail/)).toBeInTheDocument()
    // The same live region says the new step, and the focus stays where it was.
    expect(status).toBeInTheDocument()
    expect(status).toHaveTextContent('One step left')
    const button = screen.getByRole('button', { name: 'Checked just now' })
    expect(button).toHaveAttribute('aria-disabled', 'true')
    expect(button).toHaveFocus()
    await act(() => vi.advanceTimersByTimeAsync(30_000))
    await waitFor(() => expect(button).toHaveAccessibleName('Check now'))
    expect(button).not.toHaveAttribute('aria-disabled', 'true')
  })

  it('says when the records could not be looked up, and can be used again after 30 seconds', async () => {
    renderPage({
      [PATH]: answer({ status: 'VERIFYING', mx: 'missing', spf: 'missing' }),
      [`POST ${PATH}/check`]: new ApiError(502, 'check_failed', 'raw text'),
    })

    await user().click(await screen.findByRole('button', { name: 'Check now' }))

    expect(await screen.findByRole('alert')).toHaveTextContent(/could not be looked up/)
    await act(() => vi.advanceTimersByTimeAsync(30_000))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Check now' })).not.toHaveAttribute('aria-disabled', 'true'))
  })
})

describe('A domain that failed', () => {
  it('is checked again by a super admin', async () => {
    const api = renderPage({
      [PATH]: answer({ status: 'FAILED', mx: 'missing', spf: 'missing' }),
      [`PATCH ${PATH}`]: answer({ status: 'VERIFYING', mx: 'missing', spf: 'missing' }),
    })

    await user().click(await screen.findByRole('button', { name: 'Check again' }))

    expect(api.send).toHaveBeenCalledWith('PATCH', PATH, { status: 'VERIFYING' })
    expect(await screen.findByRole('button', { name: 'Check now' })).toBeInTheDocument()
  })

  it('tells a domain admin whom to ask', async () => {
    renderPage({ [PATH]: answer({ status: 'FAILED', mx: 'missing', spf: 'missing' }) }, 'DOMAIN_ADMIN')

    expect(await screen.findByText(/ask a platform admin to check again/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Check/ })).not.toBeInTheDocument()
  })
})

describe('Getting to the records', () => {
  it('leads from the overview to what is left to do', async () => {
    renderPage({ [PATH]: answer({ status: 'ACTIVE', mx: 'different', spf: 'found' }) }, 'DOMAIN_ADMIN', '/admin/domains/new.example')

    await user().click(await screen.findByRole('link', { name: 'See the DNS records' }))

    expect(window.location.pathname).toBe(PAGE)
    expect(await screen.findByRole('table', { name: STEP_2 })).toBeInTheDocument()
  })

  it('opens a domain being set up at its records', async () => {
    renderPage(
      { '/api/admin/domains': { data: [{ name: 'new.example', status: 'VERIFYING', type: 'PRIMARY' }], meta: {} } },
      'SUPER_ADMIN',
      '/admin',
    )

    expect(await screen.findByRole('link', { name: 'new.example' })).toHaveAttribute('href', PAGE)
  })

  it('speaks Thai when Thai is chosen', async () => {
    localStorage.setItem('aws-serverless-mail.language', 'th')
    renderPage({ [PATH]: answer({ status: 'VERIFYING', mx: 'missing', spf: 'different' }) })

    expect(await screen.findByText('พบแล้ว 1 จาก 2 รายการ')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'ตรวจตอนนี้' })).toBeInTheDocument()
  })
})

describe("a domain's optional records", () => {
  const ADDRESSES = 'Addresses'
  const POLICIES = 'Delivery over TLS only'

  function withHosts(changes: Record<string, unknown>, policy: DnsState = 'missing') {
    const { data, meta } = answer({ status: 'ACTIVE', mx: 'found', spf: 'found' })
    const hosts = {
      status: 'ready',
      mailHere: true,
      checkedAt: '2026-12-20T09:00:00Z',
      records: [
        { type: 'CNAME', name: 'mail.new.example', value: 'd1.cloudfront.net', purpose: 'webmail', state: 'found' },
        { type: 'CNAME', name: 'mta-sts.new.example', value: 'd1.cloudfront.net', purpose: 'mta-sts', state: 'found' },
        { type: 'TXT', name: '_mta-sts.new.example', value: 'v=STSv1; id=1', purpose: 'mta-sts', state: policy },
        { type: 'TXT', name: '_smtp._tls.new.example', value: 'v=TLSRPTv1; rua=mailto:dmarc@new.example', purpose: 'tls-reports', state: 'missing' },
      ],
      ...changes,
    }
    return { data: { ...data, hosts }, meta }
  }

  it('says nothing of them for a domain that has none', async () => {
    renderPage({ [PATH]: answer({ status: 'VERIFYING', mx: 'missing', spf: 'missing' }) })

    await screen.findByRole('table', { name: STEP_1 })
    expect(screen.queryByText(/Optional/)).not.toBeInTheDocument()
  })

  it('links to the webmail at the domain once its address works, and lists the policies apart', async () => {
    renderPage({ [PATH]: withHosts({}) })

    const link = await screen.findByRole('link', { name: 'Open mail.new.example' })
    expect(link).toHaveAttribute('href', 'https://mail.new.example/')
    expect(within(screen.getByRole('table', { name: ADDRESSES })).getAllByRole('row')).toHaveLength(3)
    const policies = within(screen.getByRole('table', { name: POLICIES })).getAllByRole('row')
    expect(policies[2]).toHaveTextContent('Reports of TLS failures')
    expect(screen.queryByText(/once the addresses above work/)).not.toBeInTheDocument()
    expect(screen.getByText(/remove the _mta-sts record and wait a day/)).toBeInTheDocument()
    // They are optional: the mail records alone say whether the domain is done.
    expect(screen.getByText('All DNS records are in place')).toBeInTheDocument()
  })

  it('looks again while the certificate is on its way, and holds the policies back until then', async () => {
    const api = renderPage({ [PATH]: withHosts({ status: 'issuing' }) })
    expect(await screen.findByText('Getting a certificate')).toBeInTheDocument()
    expect(screen.getByText(/once the addresses above work/)).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /Open mail/ })).not.toBeInTheDocument()
    api.get.mockImplementation(async () => withHosts({}))

    await act(() => vi.advanceTimersByTimeAsync(30_000))

    expect(await screen.findByRole('link', { name: 'Open mail.new.example' })).toBeInTheDocument()
  })

  it('holds the policies back while some mail goes elsewhere', async () => {
    renderPage({ [PATH]: withHosts({ mailHere: false }) })

    expect(await screen.findByText(/Publish them once the mail of the domain comes here and nowhere else/)).toBeInTheDocument()
  })

  it('asks to remove the policy once the mail goes elsewhere', async () => {
    renderPage({ [PATH]: withHosts({ mailHere: false }, 'found') })

    expect(await screen.findByText(/Remove the _mta-sts record, or some servers will not deliver/)).toBeInTheDocument()
    expect(screen.queryByText(/Publish them once/)).not.toBeInTheDocument()
  })

  it('says what the first address still needs, and who gets the reports', async () => {
    renderPage({ [PATH]: withHosts({ status: 'waiting', mailHere: false }) })

    expect(await screen.findByText(/Publish the address records below/)).toBeInTheDocument()
    expect(screen.getByText(/needs a mailbox or an alias/)).toBeInTheDocument()
  })

  it('says when a refused certificate is asked for again', async () => {
    renderPage({ [PATH]: withHosts({ status: 'refused', retryAt: '2026-12-21T09:00:00Z' }) })

    expect(await screen.findByText('No certificate')).toBeInTheDocument()
    expect(screen.getByText(/must allow amazon\.com.*again after 21 Dec 2026/)).toBeInTheDocument()
  })

  it('copies a value from its tables too', async () => {
    const writeText = vi.fn(async () => undefined)
    renderPage({ [PATH]: withHosts({}) })
    const button = await screen.findByRole('button', { name: 'Copy value of TXT _mta-sts.new.example' })
    const events = user()
    vi.spyOn(navigator.clipboard, 'writeText').mockImplementation(writeText)

    await events.click(button)

    expect(writeText).toHaveBeenCalledWith('v=STSv1; id=1')
  })
})
