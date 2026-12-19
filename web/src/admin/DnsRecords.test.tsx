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
}

function answer({ status, mx, spf, checkedAt = '2026-12-19T09:30:00Z' }: Answer) {
  return {
    data: {
      domain: { name: 'new.example', status, type: 'PRIMARY' },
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

  it('keeps the page when looking again fails', async () => {
    const api = renderPage({ [PATH]: answer({ status: 'VERIFYING', mx: 'missing', spf: 'missing' }) })
    await screen.findByText('1 of 2 records found')
    api.get.mockRejectedValue(new ApiError(503, 'unavailable', 'down'))

    await act(() => vi.advanceTimersByTimeAsync(31_000))

    expect(screen.getByRole('table', { name: STEP_1 })).toBeInTheDocument()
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

    await user().click(await screen.findByRole('button', { name: 'Check now' }))

    expect(api.send).toHaveBeenCalledWith('POST', `${PATH}/check`, {})
    expect(await screen.findByText(/can take its mail/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Check now' })).toBeDisabled()
    await act(() => vi.advanceTimersByTimeAsync(30_000))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Check now' })).toBeEnabled())
  })

  it('says when the records could not be looked up, and can be used again', async () => {
    renderPage({
      [PATH]: answer({ status: 'VERIFYING', mx: 'missing', spf: 'missing' }),
      [`POST ${PATH}/check`]: new ApiError(502, 'check_failed', 'raw text'),
    })

    await user().click(await screen.findByRole('button', { name: 'Check now' }))

    expect(await screen.findByText(/could not be looked up/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Check now' })).toBeEnabled()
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
