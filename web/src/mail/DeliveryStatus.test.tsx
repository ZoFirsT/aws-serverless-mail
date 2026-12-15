import { FluentProvider, webLightTheme } from '@fluentui/react-components'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { ApiProvider } from '../api/ApiContext'
import { fakeApi } from '../test/fakes'
import { MailPage } from './MailPage'

const ME = { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }
const FOLDERS = [
  { id: 'inbox', name: 'Inbox', role: 'inbox', total: 0, unseen: 0, sizeBytes: 0 },
  { id: 'sent', name: 'Sent', role: 'sent', total: 1, unseen: 0, sizeBytes: 1 },
]

function sentMessage(delivery?: Record<string, { status: string; at: string; detail?: string }>) {
  return {
    folder: 'sent',
    uid: 7,
    threadId: 't7',
    internalDate: '2026-12-15T09:18:00Z',
    size: 900,
    subject: 'Quarterly plan',
    from: [{ email: 'hello@example.net' }],
    to: [{ email: 'carol@example.org' }, { email: 'dave@example.org' }, { email: 'erin@example.org' }],
    snippet: 'Here it is',
    hasAttachments: false,
    flags: ['\\Seen'],
    modseq: 3,
    ...(delivery ? { delivery } : {}),
  }
}

function renderSent(message: ReturnType<typeof sentMessage>) {
  window.history.replaceState(null, '', '/mail/sent/7')
  const api = fakeApi({
    '/api/me': { data: ME, meta: {} },
    '/api/folders': { data: FOLDERS, meta: {} },
    '/api/folders/sent/messages?limit=50': { data: [message], meta: {} },
    '/api/messages/sent/7': { data: { message, body: { subject: 'Quarterly plan', text: 'Here it is' } }, meta: {} },
  })
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <FluentProvider theme={webLightTheme}>
      <QueryClientProvider client={queryClient}>
        <ApiProvider api={api}>
          <MailPage />
        </ApiProvider>
      </QueryClientProvider>
    </FluentProvider>,
  )
}

afterEach(() => window.history.replaceState(null, '', '/'))

describe('Delivery status on a sent message', () => {
  it("lists each recipient's state, problems first, with the receiving server's reply", async () => {
    renderSent(
      sentMessage({
        'carol@example.org': { status: 'delivered', at: '2026-12-15T09:18:05Z', detail: '250 Ok' },
        'dave@example.org': { status: 'bounced', at: '2026-12-15T09:18:06Z', detail: '5.1.1 smtp; 550 user unknown' },
        'erin@example.org': { status: 'complained', at: '2026-12-15T09:20:00Z' },
      }),
    )

    const region = await screen.findByRole('region', { name: 'Delivery' })
    const rows = within(region).getAllByRole('listitem')
    expect(rows.map((r) => r.textContent)).toEqual([
      expect.stringMatching(/^erin@example\.org.*Marked as spam/),
      expect.stringMatching(/^dave@example\.org.*Not delivered.*5\.1\.1 smtp; 550 user unknown/),
      expect.stringMatching(/^carol@example\.org.*Delivered.*250 Ok/),
    ])
  })

  it('names delays and refusals plainly', async () => {
    renderSent(
      sentMessage({
        'carol@example.org': { status: 'delayed', at: '2026-12-15T09:30:00Z', detail: '4.4.7 still trying' },
        'dave@example.org': { status: 'rejected', at: '2026-12-15T09:18:01Z', detail: 'Bad content' },
      }),
    )

    const region = await screen.findByRole('region', { name: 'Delivery' })
    expect(within(region).getAllByRole('listitem').map((r) => r.textContent)).toEqual([
      expect.stringMatching(/^dave@example\.org.*Not sent.*Bad content/),
      expect.stringMatching(/^carol@example\.org.*Delayed.*4\.4\.7 still trying/),
    ])
  })

  it('names a state it does not know, with the problems, and sorts ties by address', async () => {
    renderSent(
      sentMessage({
        'erin@example.org': { status: 'delivered', at: '2026-12-15T09:18:05Z' },
        'dave@example.org': { status: 'suppressed', at: '2026-12-15T09:18:05Z' },
        'carol@example.org': { status: 'delivered', at: '2026-12-15T09:18:05Z' },
        'bob@example.org': { status: 'constructor', at: '2026-12-15T09:18:05Z' },
      }),
    )

    const region = await screen.findByRole('region', { name: 'Delivery' })
    expect(within(region).getAllByRole('listitem').map((r) => r.textContent)).toEqual([
      expect.stringMatching(/^bob@example\.org.*Unknown \(constructor\)/),
      expect.stringMatching(/^dave@example\.org.*Unknown \(suppressed\)/),
      expect.stringMatching(/^carol@example\.org.*Delivered/),
      expect.stringMatching(/^erin@example\.org.*Delivered/),
    ])
  })

  it("shows a server's reply as text, never as markup", async () => {
    renderSent(
      sentMessage({
        'dave@example.org': {
          status: 'bounced',
          at: '2026-12-15T09:18:06Z',
          detail: '<img src=x onerror=alert(1)> <a href="https://evil.example">click</a>',
        },
      }),
    )

    const region = await screen.findByRole('region', { name: 'Delivery' })
    expect(within(region).queryByRole('img')).toBeNull()
    expect(within(region).queryByRole('link')).toBeNull()
    expect(within(region).getByText('<img src=x onerror=alert(1)> <a href="https://evil.example">click</a>')).toBeInTheDocument()
  })

  it('drops the bidi controls a server could use to disguise its reply', async () => {
    renderSent(sentMessage({ 'dave@example.org': { status: 'bounced', at: '2026-12-15T09:18:06Z', detail: 'user \u202Eknown\u202C' } }))

    const region = await screen.findByRole('region', { name: 'Delivery' })
    expect(within(region).getByText('user known')).toBeInTheDocument()
  })

  it.each([
    ['without delivery states', undefined],
    ['with an empty delivery map', {}],
  ])('shows nothing for a message %s', async (_, delivery) => {
    renderSent(sentMessage(delivery))

    await screen.findByRole('heading', { name: 'Quarterly plan' })
    expect(screen.queryByRole('region', { name: 'Delivery' })).toBeNull()
  })
})
