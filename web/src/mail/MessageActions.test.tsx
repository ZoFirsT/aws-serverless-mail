import { FluentProvider, webLightTheme } from '@fluentui/react-components'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it } from 'vitest'
import { ApiProvider } from '../api/ApiContext'
import { ApiError } from '../api/client'
import { fakeApi } from '../test/fakes'
import { MailPage } from './MailPage'
import { MESSAGE_LIST_ID } from './listFocus'

const ME = { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }

function message(folder: string, uid: number, flags: string[] = []) {
  return {
    folder,
    uid,
    threadId: `t${uid}`,
    internalDate: '2026-12-13T09:30:00+07:00',
    size: 1200,
    subject: 'Lunch',
    from: [{ name: 'Alice', email: 'alice@example.org' }],
    to: [{ email: 'hello@example.net' }],
    snippet: 'See you',
    hasAttachments: false,
    flags,
    modseq: 2,
  }
}

const FOLDERS = [
  { id: 'inbox', name: 'Inbox', role: 'inbox', total: 1, unseen: 1, sizeBytes: 1 },
  { id: 'archive', name: 'Archive', role: 'archive', total: 0, unseen: 0, sizeBytes: 0 },
  { id: 'trash', name: 'Trash', role: 'trash', total: 1, unseen: 0, sizeBytes: 1 },
]

function routes(overrides: Parameters<typeof fakeApi>[0] = {}): Parameters<typeof fakeApi>[0] {
  const unread = message('inbox', 2)
  return {
    '/api/me': { data: ME, meta: {} },
    '/api/folders': { data: FOLDERS, meta: {} },
    '/api/folders/inbox/messages?limit=50': { data: [unread], meta: {} },
    '/api/folders/trash/messages?limit=50': { data: [message('trash', 5, ['\\Seen'])], meta: {} },
    '/api/messages/inbox/2': { data: { message: unread, body: { subject: 'Lunch', text: 'hi' } }, meta: {} },
    '/api/messages/trash/5': { data: { message: message('trash', 5, ['\\Seen']), body: { subject: 'Lunch', text: 'hi' } }, meta: {} },
    'PATCH /api/messages/inbox/2': { data: message('inbox', 2, ['\\Seen']), meta: {} },
    ...overrides,
  }
}

function renderAt(path: string, api = fakeApi(routes())) {
  window.history.replaceState(null, '', path)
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
  return api
}

afterEach(() => window.history.replaceState(null, '', '/'))

describe('Message actions', () => {
  it('marks a message read when it is opened, once, and shows it read in the list', async () => {
    const api = renderAt('/mail/inbox/2')

    await waitFor(() => expect(api.send).toHaveBeenCalledWith('PATCH', '/api/messages/inbox/2', { seen: true }))
    expect(await screen.findByRole('button', { name: 'Mark unread' })).toBeInTheDocument()
    const row = await screen.findByRole('link', { name: /Lunch/ })
    await waitFor(() => expect(row.getAttribute('aria-label')).not.toMatch(/^Unread/))
    expect(api.send).toHaveBeenCalledTimes(1)
  })

  it('marks it unread again and flags it', async () => {
    const user = userEvent.setup()
    const api = renderAt(
      '/mail/inbox/2',
      fakeApi(
        routes({
          // Already read, so opening it changes nothing.
          '/api/folders/inbox/messages?limit=50': { data: [message('inbox', 2, ['\\Seen'])], meta: {} },
          '/api/messages/inbox/2': { data: { message: message('inbox', 2, ['\\Seen']), body: { subject: 'Lunch', text: 'hi' } }, meta: {} },
          'PATCH /api/messages/inbox/2': { data: message('inbox', 2, ['\\Flagged', '\\Seen']), meta: {} },
        }),
      ),
    )

    await user.click(await screen.findByRole('button', { name: 'Flag' }))
    await waitFor(() => expect(api.send).toHaveBeenCalledWith('PATCH', '/api/messages/inbox/2', { flagged: true }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Flag' })).toHaveAttribute('aria-pressed', 'true'))
    expect(await screen.findByRole('link', { name: /Flagged\./ })).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Mark unread' }))
    expect(api.send).toHaveBeenCalledWith('PATCH', '/api/messages/inbox/2', { seen: false })
  })

  it('moves the message to another folder and closes it', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/inbox/2', fakeApi(routes({ 'POST /api/messages/inbox/2/move': { data: message('archive', 1), meta: {} } })))

    await user.click(await screen.findByRole('button', { name: 'Move to' }))
    const menu = await screen.findByRole('menu')
    expect(within(menu).queryByRole('menuitem', { name: 'Inbox' })).not.toBeInTheDocument()
    await user.click(within(menu).getByRole('menuitem', { name: 'Archive' }))

    expect(api.send).toHaveBeenCalledWith('POST', '/api/messages/inbox/2/move', { folder: 'archive' })
    await waitFor(() => expect(window.location.pathname).toBe('/mail/inbox'))
    expect(screen.queryByRole('link', { name: /Lunch/ })).not.toBeInTheDocument()
  })

  it('moves a deleted message to the trash', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/inbox/2', fakeApi(routes({ 'DELETE /api/messages/inbox/2': { data: message('trash', 6), meta: {} } })))

    await user.click(await screen.findByRole('button', { name: 'Delete' }))

    expect(api.send).toHaveBeenCalledWith('DELETE', '/api/messages/inbox/2')
    await waitFor(() => expect(window.location.pathname).toBe('/mail/inbox'))
  })

  it('asks before deleting a message in the trash for good', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/trash/5', fakeApi(routes({ 'DELETE /api/messages/trash/5': { data: undefined, meta: {} } })))

    await user.click(await screen.findByRole('button', { name: 'Delete forever' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Delete this message for good?' })
    await user.click(within(confirm).getByRole('button', { name: 'Cancel' }))
    expect(api.send).not.toHaveBeenCalledWith('DELETE', '/api/messages/trash/5')

    await user.click(screen.getByRole('button', { name: 'Delete forever' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete forever' }))
    expect(api.send).toHaveBeenCalledWith('DELETE', '/api/messages/trash/5')
    // The message and its toolbar are gone; focus goes on to the list (#75),
    // not to the page body, though the confirmation may still be fading out.
    await waitFor(() => expect(document.getElementById(MESSAGE_LIST_ID)).toHaveFocus())
  })

  it('keeps a failed mark-read on open quiet, and still marks read on request', async () => {
    const user = userEvent.setup()
    const busy = new ApiError(503, 'unavailable', 'The mail service is not available. Try again later.')
    const api = renderAt('/mail/inbox/2', fakeApi(routes({ 'PATCH /api/messages/inbox/2': busy })))

    await waitFor(() => expect(api.send).toHaveBeenCalledWith('PATCH', '/api/messages/inbox/2', { seen: true }))
    expect(await screen.findByRole('button', { name: 'Mark read' })).toBeInTheDocument()
    expect(screen.queryByText(/not available/)).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Mark read' }))
    expect(await screen.findByText(/not available/)).toBeInTheDocument()
  })

  it('shows only the last action\'s failure', async () => {
    const user = userEvent.setup()
    const flagFailed = new ApiError(503, 'busy', 'the mailbox is busy; try again')
    const api = fakeApi(
      routes({
        '/api/messages/inbox/2': { data: { message: message('inbox', 2, ['\\Seen']), body: { subject: 'Lunch', text: 'hi' } }, meta: {} },
        'PATCH /api/messages/inbox/2': flagFailed,
        'DELETE /api/messages/inbox/2': new ApiError(404, 'not_found', 'no such message'),
      }),
    )
    renderAt('/mail/inbox/2', api)

    await user.click(await screen.findByRole('button', { name: 'Flag' }))
    expect(await screen.findByText(/Something else was changing this/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Delete' }))

    expect(await screen.findByText(/It is no longer there/)).toBeInTheDocument()
    expect(screen.queryByText(/Something else was changing this/)).not.toBeInTheDocument()
  })

  it('says when a change failed', async () => {
    const user = userEvent.setup()
    const gone = new ApiError(404, 'not_found', 'no such message')
    renderAt('/mail/inbox/2', fakeApi(routes({ 'DELETE /api/messages/inbox/2': gone })))

    await user.click(await screen.findByRole('button', { name: 'Delete' }))

    const failure = await screen.findByText(/It is no longer there/)
    // With the buttons, which stay in view however far down the message the reader is.
    expect(screen.getByRole('toolbar', { name: 'Message actions' }).parentElement).toContainElement(failure)
  })
})
