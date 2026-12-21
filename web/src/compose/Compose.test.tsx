import { FluentProvider, webLightTheme } from '@fluentui/react-components'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiProvider } from '../api/ApiContext'
import { ApiError } from '../api/client'
import { IDENTITIES_KEY } from '../api/queries'
import { MailPage } from '../mail/MailPage'
import { fakeApi } from '../test/fakes'

// Uploads go to S3 over XHR; here each one arrives at once.
vi.mock('../api/upload', () => ({
  putFile: vi.fn(async (_ticket: unknown, _file: File, onProgress: (fraction: number) => void) => onProgress(1)),
}))

const ME = { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }

const MESSAGE = {
  folder: 'inbox',
  uid: 2,
  threadId: 't2',
  internalDate: '2026-12-13T09:30:00+07:00',
  size: 1200,
  subject: 'Lunch',
  from: [{ name: 'Alice', email: 'alice@example.org' }],
  to: [{ email: 'hello@example.net' }],
  snippet: 'See you',
  hasAttachments: false,
  flags: [],
  modseq: 2,
}

const BODY = { subject: 'Lunch', text: 'See you at noon.', messageId: 'lunch@example.org', references: [] }
const SENT = { data: { id: '01OUT', messageId: '<01OUT@example.net>' }, meta: {} }
const IDENTITIES = {
  data: [
    { address: 'hello@example.net', kind: 'mailbox' },
    { address: 'sales@example.net', kind: 'alias' },
  ],
  meta: {},
}

const DRAFT_SAVED = { data: { uid: 11, modseq: 40 }, meta: {} }

const DRAFT = {
  ...MESSAGE,
  folder: 'drafts',
  uid: 9,
  subject: 'Re: Lunch',
  from: [{ email: 'sales@example.net' }],
  to: [{ email: 'carol@example.org' }],
  flags: ['\\Draft', '\\Seen'],
}

const DRAFT_BODY = {
  subject: 'Re: Lunch',
  text: 'Half done',
  html: '<p>Half <strong>done</strong></p>',
  bcc: [{ email: 'secret@example.org' }],
  inReplyTo: ['lunch@example.org'],
  references: ['lunch@example.org'],
}

function draftRoutes(): Parameters<typeof fakeApi>[0] {
  return routes({
    '/api/folders/drafts/messages?limit=50': { data: [DRAFT], meta: {} },
    '/api/messages/drafts/9': { data: { message: DRAFT, body: DRAFT_BODY }, meta: {} },
    '/api/settings/signature': { data: { text: 'Hello Team' }, meta: {} },
    'POST /api/drafts': DRAFT_SAVED,
    'DELETE /api/drafts/9': { data: null, meta: {} },
  })
}

function routes(overrides: Parameters<typeof fakeApi>[0] = {}): Parameters<typeof fakeApi>[0] {
  return {
    '/api/me': { data: ME, meta: {} },
    '/api/folders': { data: [{ id: 'inbox', name: 'Inbox', role: 'inbox', total: 1, unseen: 0, sizeBytes: 1 }], meta: {} },
    '/api/folders/inbox/messages?limit=50': { data: [MESSAGE], meta: {} },
    '/api/messages/inbox/2': { data: { message: MESSAGE, body: BODY }, meta: {} },
    '/api/identities': IDENTITIES,
    '/api/settings/signature': { data: { text: '' }, meta: {} },
    'POST /api/send': SENT,
    ...overrides,
  }
}

function renderAt(path: string, api = fakeApi(routes())) {
  return renderWithClient(path, api).api
}

function renderWithClient(path: string, api: ReturnType<typeof fakeApi>) {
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
  return { api, queryClient }
}

afterEach(() => window.history.replaceState(null, '', '/'))

/**
 * The compose drawer once its form can be used. Right after it opens, Fluent's
 * focus trap may hide it from the accessibility tree for a moment while focus
 * moves in; a slow runner then catches it hidden (#114).
 */
async function composeDrawer(name: string): Promise<HTMLElement> {
  const drawer = await screen.findByRole('dialog', { name })
  await within(drawer).findByRole('combobox', { name: 'From' })
  return drawer
}

/**
 * Waits until a confirmation has left the page, hidden or not, and focus is
 * back in the drawer. Until then focus sits on the page body, the drawer is not
 * the active modal, and Fluent's focus manager may mark it aria-hidden; acting
 * in that moment fails on slow runners (#114).
 */
async function confirmClosed(drawer: HTMLElement): Promise<void> {
  await waitFor(() => expect(screen.queryByRole('alertdialog', { hidden: true })).not.toBeInTheDocument())
  await waitFor(() => expect(drawer).toContainElement(document.activeElement as HTMLElement))
}

/** Each message carries one idempotency key, the same on every try. */
const SEND_KEY = { idempotencyKey: expect.stringMatching(/^[0-9a-f-]{36}$/) }

describe('Compose', () => {
  it('writes a new message from me and sends it', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/inbox')

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    expect(within(drawer).getByRole('combobox', { name: 'From' })).toHaveValue('hello@example.net')
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'Carol <carol@example.org>, dave@example.org')
    await user.type(within(drawer).getByRole('textbox', { name: 'Subject' }), 'Hello')
    await user.type(await within(drawer).findByRole('textbox', { name: 'Message' }), 'Hi there')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    expect(api.send).toHaveBeenCalledWith(
      'POST',
      '/api/send',
      {
        from: { address: 'hello@example.net' },
        to: [{ name: 'Carol', address: 'carol@example.org' }, { address: 'dave@example.org' }],
        cc: [],
        bcc: [],
        subject: 'Hello',
        text: 'Hi there',
        html: '<p>Hi there</p>',
      },
      SEND_KEY,
    )
    expect(await screen.findByText('Message sent')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New message' })).not.toBeInTheDocument())
  })

  it('sends as an alias that forwards to me', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/inbox')

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    const from = within(drawer).getByRole('combobox', { name: 'From' })
    await within(drawer).findByRole('option', { name: 'sales@example.net' })
    await user.selectOptions(from, 'sales@example.net')
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'carol@example.org')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    expect(api.send).toHaveBeenCalledWith('POST', '/api/send', expect.objectContaining({ from: { address: 'sales@example.net' } }), SEND_KEY)
  })

  it('replies from the alias the message came to', async () => {
    const user = userEvent.setup()
    const toSales = { ...MESSAGE, to: [{ email: 'Sales@Example.net' }] }
    const api = renderAt(
      '/mail/inbox/2',
      fakeApi(
        routes({
          '/api/folders/inbox/messages?limit=50': { data: [toSales], meta: {} },
          '/api/messages/inbox/2': { data: { message: toSales, body: BODY }, meta: {} },
        }),
      ),
    )

    const reply = await screen.findByRole('button', { name: 'Reply' })
    await waitFor(() => expect(reply).toBeEnabled())
    await user.click(reply)
    const drawer = await composeDrawer('Reply')
    await waitFor(() => expect(within(drawer).getByRole('combobox', { name: 'From' })).toHaveValue('sales@example.net'))
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    expect(api.send).toHaveBeenCalledWith('POST', '/api/send', expect.objectContaining({ from: { address: 'sales@example.net' } }), SEND_KEY)
  })

  it('sends under my sender name, from any of my addresses, and shows it', async () => {
    const user = userEvent.setup()
    const named = {
      data: [
        { address: 'hello@example.net', kind: 'mailbox', name: 'Hello Team' },
        { address: 'sales@example.net', kind: 'alias', name: 'Hello Team' },
      ],
      meta: {},
    }
    const api = renderAt('/mail/inbox', fakeApi(routes({ '/api/identities': named })))

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    const from = within(drawer).getByRole('combobox', { name: 'From' })
    await user.selectOptions(from, await within(drawer).findByRole('option', { name: 'Hello Team <sales@example.net>' }))
    expect(within(drawer).queryByText(/Sender name/)).not.toBeInTheDocument()
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'carol@example.org')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    const request = expect.objectContaining({ from: { address: 'sales@example.net', name: 'Hello Team' } })
    expect(api.send).toHaveBeenCalledWith('POST', '/api/send', request, SEND_KEY)
  })

  it('says where to set a sender name while I have none', async () => {
    const user = userEvent.setup()
    renderAt('/mail/inbox')

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')

    expect(await within(drawer).findByText(/Add your name under Sender name in the account menu/)).toBeInTheDocument()
  })

  it('keeps my name, and says nothing is wrong, when the list only fails to refresh', async () => {
    const user = userEvent.setup()
    const { queryClient } = renderWithClient('/mail/inbox', fakeApi(routes({ '/api/identities': new ApiError(503, 'unavailable', 'try again later') })))
    // Loaded a while ago, so opening a message asks again.
    queryClient.setQueryData(IDENTITIES_KEY, [{ address: 'hello@example.net', kind: 'mailbox', name: 'Hello Team' }], { updatedAt: 1 })

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    await waitFor(() => expect(queryClient.getQueryState(IDENTITIES_KEY)?.status).toBe('error'))

    expect(within(drawer).getByRole('combobox', { name: 'From' })).toHaveDisplayValue('Hello Team <hello@example.net>')
    expect(within(drawer).queryByText(/could not be loaded/)).not.toBeInTheDocument()
  })

  it('still sends from my own address when the list of identities cannot load', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/inbox', fakeApi(routes({ '/api/identities': new ApiError(503, 'unavailable', 'try again later') })))

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    expect(await within(drawer).findByText(/aliases could not be loaded/)).toBeInTheDocument()
    expect(within(drawer).getByRole('combobox', { name: 'From' })).toHaveValue('hello@example.net')
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'carol@example.org')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    expect(api.send).toHaveBeenCalledWith('POST', '/api/send', expect.objectContaining({ from: { address: 'hello@example.net' } }), SEND_KEY)
  })

  it('starts every message with my signature under it', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/inbox', fakeApi(routes({ '/api/settings/signature': { data: { text: 'Hello\nACME' }, meta: {} } })))

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'carol@example.org')
    await user.type(await within(drawer).findByRole('textbox', { name: 'Message' }), 'Hi')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    expect(api.send).toHaveBeenCalledWith('POST', '/api/send', expect.objectContaining({ text: 'Hi\n\n-- \nHello\nACME' }), SEND_KEY)
  })

  it('replies to the open message, quoting it, in its thread', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/inbox/2')

    const reply = await screen.findByRole('button', { name: 'Reply' })
    // The body shows in a sandboxed frame; the button is enabled once it has loaded.
    await waitFor(() => expect(reply).toBeEnabled())
    await user.click(reply)
    const drawer = await composeDrawer('Reply')
    expect(within(drawer).getByRole('textbox', { name: 'To' })).toHaveValue('Alice <alice@example.org>')
    expect(within(drawer).getByRole('textbox', { name: 'Subject' })).toHaveValue('Re: Lunch')
    const message = await within(drawer).findByRole('textbox', { name: 'Message' })
    expect(within(message).getByText('See you at noon.').closest('blockquote')).not.toBeNull()
    await user.type(message, 'Sounds good')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    expect(api.send).toHaveBeenCalledWith(
      'POST',
      '/api/send',
      expect.objectContaining({
        inReplyTo: '<lunch@example.org>',
        references: ['<lunch@example.org>'],
        text: expect.stringMatching(/^Sounds good\n\nOn .* Alice wrote:\n> See you at noon\.$/),
        html: expect.stringContaining('<blockquote><p>See you at noon.</p></blockquote>'),
      }),
      SEND_KEY,
    )
  })

  it('forwards the open message with its headers', async () => {
    const user = userEvent.setup()
    renderAt('/mail/inbox/2')

    const forward = await screen.findByRole('button', { name: 'Forward' })
    await waitFor(() => expect(forward).toBeEnabled())
    await user.click(forward)
    const drawer = await composeDrawer('Forward')

    expect(within(drawer).getByRole('textbox', { name: 'Subject' })).toHaveValue('Fwd: Lunch')
    expect((await within(drawer).findByRole('textbox', { name: 'Message' })).textContent).toContain('From: Alice <alice@example.org>')
  })

  it('formats words and sends them as HTML, with a plain-text part', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/inbox')

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'carol@example.org')
    const message = await within(drawer).findByRole('textbox', { name: 'Message' })
    await user.type(message, 'Say ')
    const bold = within(drawer).getByRole('button', { name: 'Bold' })
    await user.click(bold)
    await waitFor(() => expect(bold).toHaveAttribute('aria-pressed', 'true'))
    expect(message).toHaveFocus()
    await user.keyboard('loud')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    expect(api.send).toHaveBeenCalledWith(
      'POST',
      '/api/send',
      expect.objectContaining({ text: 'Say loud', html: '<p>Say <strong>loud</strong></p>' }),
      SEND_KEY,
    )
  })

  it('says what to fix before asking the API', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/inbox')

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))
    expect(within(drawer).getByText('Add at least one recipient.')).toBeInTheDocument()
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'nobody')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    expect(within(drawer).getByText('Not an address: nobody')).toBeInTheDocument()
    expect(api.send).not.toHaveBeenCalled()
  })

  it('shows why the API refused, and keeps what was written', async () => {
    const user = userEvent.setup()
    const limit = new ApiError(429, 'send_limit', 'the daily sending limit is reached; try again tomorrow')
    renderAt('/mail/inbox', fakeApi(routes({ 'POST /api/send': limit })))

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'carol@example.org')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    expect(await within(drawer).findByText(/daily sending limit/)).toBeInTheDocument()
    expect(within(drawer).getByRole('textbox', { name: 'To' })).toHaveValue('carol@example.org')
  })

  it('retries a send with the same key, so a lost answer never sends twice', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/inbox')
    api.send.mockRejectedValueOnce(new ApiError(0, 'unreachable_write', 'no answer'))

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'carol@example.org')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))
    await within(drawer).findByText(/Could not reach/)
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    expect(await screen.findByText('Message sent')).toBeInTheDocument()
    const keys = api.send.mock.calls.filter((call) => call[1] === '/api/send').map((call) => call[3]?.idempotencyKey)
    expect(keys).toHaveLength(2)
    expect(keys[0]).toBe(keys[1])
  })

  it('sends a message edited after a failure with a new key', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/inbox')
    api.send.mockRejectedValueOnce(new ApiError(0, 'unreachable_write', 'no answer'))

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'carol@example.org')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))
    await within(drawer).findByText(/Could not reach/)
    await user.type(within(drawer).getByRole('textbox', { name: 'Subject' }), 'Hello')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    expect(await screen.findByText('Message sent')).toBeInTheDocument()
    const keys = api.send.mock.calls.filter((call) => call[1] === '/api/send').map((call) => call[3]?.idempotencyKey)
    expect(keys).toHaveLength(2)
    expect(keys[0]).not.toBe(keys[1])
  })

  it('starts a new message in To, not on the drawer’s Close button', async () => {
    const user = userEvent.setup()
    renderAt('/mail/inbox')

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')

    await waitFor(() => expect(within(drawer).getByRole('textbox', { name: 'To' })).toHaveFocus())
  })

  it('keeps Cc and Bcc out of the way until one is asked for', async () => {
    const user = userEvent.setup()
    renderAt('/mail/inbox')

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    expect(within(drawer).queryByRole('textbox', { name: 'Cc' })).not.toBeInTheDocument()
    expect(within(drawer).queryByRole('textbox', { name: 'Bcc' })).not.toBeInTheDocument()

    await user.click(within(drawer).getByRole('button', { name: 'Add Cc' }))

    expect(within(drawer).getByRole('textbox', { name: 'Cc' })).toHaveFocus()
    expect(within(drawer).queryByRole('button', { name: 'Add Cc' })).not.toBeInTheDocument()
    expect(within(drawer).queryByRole('textbox', { name: 'Bcc' })).not.toBeInTheDocument()

    await user.click(within(drawer).getByRole('button', { name: 'Add Bcc' }))

    expect(within(drawer).getByRole('textbox', { name: 'Bcc' })).toHaveFocus()
    expect(within(drawer).getByRole('textbox', { name: 'Cc' })).toBeInTheDocument()
  })

  it('leaves a field that was opened open, even once it is empty again', async () => {
    const user = userEvent.setup()
    renderAt('/mail/inbox')

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    await user.click(within(drawer).getByRole('button', { name: 'Add Cc' }))
    const cc = within(drawer).getByRole('textbox', { name: 'Cc' })
    await user.type(cc, 'carol@example.org')
    await user.clear(cc)

    expect(within(drawer).getByRole('textbox', { name: 'Cc' })).toHaveValue('')
    expect(within(drawer).queryByRole('button', { name: 'Add Cc' })).not.toBeInTheDocument()
  })

  it('shows Cc from the start in a reply to everyone who was copied', async () => {
    const user = userEvent.setup()
    const copied = { ...BODY, cc: [{ email: 'carol@example.org' }] }
    renderAt('/mail/inbox/2', fakeApi(routes({ '/api/messages/inbox/2': { data: { message: MESSAGE, body: copied }, meta: {} } })))

    const replyAll = await screen.findByRole('button', { name: 'Reply all' })
    await waitFor(() => expect(replyAll).toBeEnabled())
    await user.click(replyAll)
    const drawer = await composeDrawer('Reply')

    expect(within(drawer).getByRole('textbox', { name: 'Cc' })).toHaveValue('carol@example.org')
    expect(within(drawer).queryByRole('button', { name: 'Add Cc' })).not.toBeInTheDocument()
    expect(within(drawer).getByRole('button', { name: 'Add Bcc' })).toBeInTheDocument()
  })

  it('sends to the Cc and Bcc that were added', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/inbox')

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'bob@example.org')
    await user.click(within(drawer).getByRole('button', { name: 'Add Cc' }))
    await user.type(within(drawer).getByRole('textbox', { name: 'Cc' }), 'carol@example.org')
    await user.click(within(drawer).getByRole('button', { name: 'Add Bcc' }))
    await user.type(within(drawer).getByRole('textbox', { name: 'Bcc' }), 'dan@example.org')
    await user.type(within(drawer).getByRole('textbox', { name: 'Subject' }), 'Hello')
    await user.type(await within(drawer).findByRole('textbox', { name: 'Message' }), 'Hi there')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    await waitFor(() =>
      expect(api.send).toHaveBeenCalledWith(
        'POST',
        '/api/send',
        expect.objectContaining({ cc: [{ address: 'carol@example.org' }], bcc: [{ address: 'dan@example.org' }] }),
        SEND_KEY,
      ),
    )
  })

  it('starts a reply in the message, above the quote', async () => {
    const user = userEvent.setup()
    renderAt('/mail/inbox/2')
    const reply = await screen.findByRole('button', { name: 'Reply' })
    await waitFor(() => expect(reply).toBeEnabled())

    await user.click(reply)
    const drawer = await composeDrawer('Reply')

    const message = await within(drawer).findByRole('textbox', { name: 'Message' })
    await waitFor(() => expect(message).toHaveFocus())
  })

  it('opens a saved draft that has recipients in the message', async () => {
    const user = userEvent.setup()
    renderAt('/mail/drafts/9', fakeApi(draftRoutes()))
    const edit = await screen.findByRole('button', { name: 'Edit draft' })
    await waitFor(() => expect(edit).toBeEnabled())

    await user.click(edit)
    const drawer = await composeDrawer('Draft')

    expect(within(drawer).getByRole('textbox', { name: 'To' })).toHaveValue('carol@example.org')
    const message = await within(drawer).findByRole('textbox', { name: 'Message' })
    await waitFor(() => expect(message).toHaveFocus())
  })

  it('gives focus back to New message once the message is sent', async () => {
    const user = userEvent.setup()
    renderAt('/mail/inbox')
    const newMessage = await screen.findByRole('button', { name: 'New message' })

    await user.click(newMessage)
    const drawer = await composeDrawer('New message')
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'carol@example.org')
    await user.type(await within(drawer).findByRole('textbox', { name: 'Message' }), 'Hi')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    await waitFor(() => expect(screen.queryByRole('dialog', { hidden: true })).not.toBeInTheDocument())
    expect(newMessage).toHaveFocus()
  })

  it('starts a new message on c', async () => {
    const user = userEvent.setup()
    renderAt('/mail/inbox')
    await screen.findByRole('button', { name: 'New message' })
    await waitFor(() => expect(screen.getByRole('button', { name: 'New message' })).toBeEnabled())

    await user.keyboard('c')

    expect(await screen.findByRole('dialog', { name: 'New message' })).toBeInTheDocument()
  })

  it('says so when the editor cannot load, instead of failing the page', async () => {
    vi.resetModules()
    vi.doMock('./ComposeDrawer', () => Promise.reject(new Error('chunk failed')))
    const { ComposeProvider, useCompose } = await import('./ComposeContext')
    const { newDraft } = await import('./draft')
    // A fresh module graph has its own API context.
    const { ApiProvider: FreshApiProvider } = await import('../api/ApiContext')
    function Opener() {
      const compose = useCompose()
      return <button onClick={() => compose(newDraft())}>Write</button>
    }
    const user = userEvent.setup()
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <FluentProvider theme={webLightTheme}>
        <QueryClientProvider client={queryClient}>
          <FreshApiProvider api={fakeApi(routes())}>
            <ComposeProvider>
              <Opener />
            </ComposeProvider>
          </FreshApiProvider>
        </QueryClientProvider>
      </FluentProvider>,
    )

    await user.click(await screen.findByRole('button', { name: 'Write' }))
    const alert = await screen.findByRole('alertdialog', { name: 'The editor did not load' })
    await user.click(within(alert).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument())
    expect(screen.getByRole('button', { name: 'Write' })).toBeInTheDocument()
    vi.doUnmock('./ComposeDrawer')
  })

  it('closes at once when nothing was written', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/inbox')

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    await user.click(within(drawer).getByRole('button', { name: 'Discard' }))

    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New message' })).not.toBeInTheDocument())
    expect(api.send).not.toHaveBeenCalled()
  })

  it('keeps what was written in Drafts when the drawer closes', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/inbox', fakeApi(routes({ 'POST /api/drafts': DRAFT_SAVED })))

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    await user.click(within(drawer).getByRole('button', { name: 'Add Bcc' }))
    await user.type(within(drawer).getByRole('textbox', { name: 'Bcc' }), 'secret@example.org')
    await user.type(within(drawer).getByRole('textbox', { name: 'Subject' }), 'Ideas')
    await user.click(within(drawer).getByRole('button', { name: 'Close' }))

    expect(await screen.findByText('Draft saved')).toBeInTheDocument()
    expect(api.send).toHaveBeenCalledWith(
      'POST',
      '/api/drafts',
      expect.objectContaining({ subject: 'Ideas', bcc: [{ address: 'secret@example.org' }], to: [], replaces: 0 }),
    )
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New message' })).not.toBeInTheDocument())
  })

  it('asks before closing a draft that could not be saved', async () => {
    const user = userEvent.setup()
    renderAt('/mail/inbox')

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'carol@exa')
    await user.click(within(drawer).getByRole('button', { name: 'Close' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Close without saving?' })
    expect(confirm).toHaveTextContent('Not an address: carol@exa')
    await user.click(within(confirm).getByRole('button', { name: 'Cancel' }))
    await confirmClosed(drawer)
    expect(within(drawer).getByRole('textbox', { name: 'To' })).toHaveValue('carol@exa')

    await user.click(within(drawer).getByRole('button', { name: 'Close' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Close' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New message' })).not.toBeInTheDocument())
  })

  it('asks before throwing a message away', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/inbox')

    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    await user.type(within(drawer).getByRole('textbox', { name: 'Subject' }), 'Draft')
    await user.click(within(drawer).getByRole('button', { name: 'Discard' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Discard this draft?' })
    await user.click(within(confirm).getByRole('button', { name: 'Cancel' }))
    await confirmClosed(drawer)
    expect(within(drawer).getByRole('textbox', { name: 'Subject' })).toHaveValue('Draft')

    await user.click(within(drawer).getByRole('button', { name: 'Discard' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Discard' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New message' })).not.toBeInTheDocument())
    // Never saved, so there is nothing to delete.
    expect(api.send).not.toHaveBeenCalledWith('DELETE', expect.anything())
  })

  it('opens a saved draft to go on writing it, and deletes it once sent', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/drafts/9', fakeApi(draftRoutes()))

    const edit = await screen.findByRole('button', { name: 'Edit draft' })
    await waitFor(() => expect(edit).toBeEnabled())
    expect(screen.queryByRole('button', { name: 'Reply' })).not.toBeInTheDocument()
    await user.click(edit)
    const drawer = await composeDrawer('Draft')
    expect(within(drawer).getByRole('combobox', { name: 'From' })).toHaveValue('sales@example.net')
    expect(within(drawer).getByRole('textbox', { name: 'To' })).toHaveValue('carol@example.org')
    expect(within(drawer).getByRole('textbox', { name: 'Bcc' })).toHaveValue('secret@example.org')
    // A field with someone in it is there from the start; the empty one still waits.
    expect(within(drawer).queryByRole('textbox', { name: 'Cc' })).not.toBeInTheDocument()
    expect(within(drawer).getByRole('button', { name: 'Add Cc' })).toBeInTheDocument()
    expect(within(drawer).queryByRole('button', { name: 'Add Bcc' })).not.toBeInTheDocument()
    const message = await within(drawer).findByRole('textbox', { name: 'Message' })
    // The formatting comes back, and the signature is not added again.
    expect(within(message).getByText('done').tagName).toBe('STRONG')
    expect(message.textContent).not.toContain('Hello Team')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    expect(api.send).toHaveBeenCalledWith(
      'POST',
      '/api/send',
      expect.objectContaining({ from: { address: 'sales@example.net' }, inReplyTo: '<lunch@example.org>', text: 'Half done' }),
      SEND_KEY,
    )
    await waitFor(() => expect(api.send).toHaveBeenCalledWith('DELETE', '/api/drafts/9'))
  })

  it('throws a saved draft away after asking', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/drafts/9', fakeApi(draftRoutes()))

    const edit = await screen.findByRole('button', { name: 'Edit draft' })
    await waitFor(() => expect(edit).toBeEnabled())
    await user.click(edit)
    const drawer = await composeDrawer('Draft')
    await user.click(within(drawer).getByRole('button', { name: 'Discard' }))
    await user.click(within(await screen.findByRole('alertdialog', { name: 'Discard this draft?' })).getByRole('button', { name: 'Discard' }))

    await waitFor(() => expect(api.send).toHaveBeenCalledWith('DELETE', '/api/drafts/9'))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Draft' })).not.toBeInTheDocument())
  })

  it('deletes a saved draft for good, after asking', async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/drafts/9', fakeApi({ ...draftRoutes(), 'DELETE /api/messages/drafts/9': { data: null, meta: {} } }))

    const remove = await screen.findByRole('button', { name: 'Delete forever' })
    await user.click(remove)
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete forever' }))

    await waitFor(() => expect(api.send).toHaveBeenCalledWith('DELETE', '/api/messages/drafts/9'))
  })
})

describe('Compose attachments', () => {
  const UPLOAD_ID = '01JFQ8Z5T3E6V9W2X4Y7A1B0CD'
  const TICKET = {
    data: { id: UPLOAD_ID, url: 'https://bucket.example/upload', headers: { 'Content-Type': 'application/pdf' }, expiresAt: '2026-12-16T09:15:00Z' },
    meta: {},
  }
  const FILES_BODY = {
    ...BODY,
    html: '<p>See you at noon. <img src="cid:logo"></p>',
    attachments: [
      { part: '2', filename: 'report.pdf', contentType: 'application/pdf', size: 2048 },
      { part: '3', filename: 'logo.png', contentType: 'image/png', contentId: 'logo', size: 10, inline: true },
      { part: '4', filename: 'notes.txt', contentType: 'text/plain', size: 5 },
    ],
  }

  async function newMessage(api = renderAt('/mail/inbox', fakeApi(routes({ 'POST /api/uploads': TICKET })))) {
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'New message' }))
    const drawer = await composeDrawer('New message')
    return { api, user, drawer }
  }

  function attach(drawer: HTMLElement, ...files: File[]) {
    fireEvent.change(within(drawer).getByLabelText('Files to attach'), { target: { files } })
  }

  it('uploads an attached file and sends it by its upload ID', async () => {
    const { api, user, drawer } = await newMessage()
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'carol@example.org')

    attach(drawer, new File(['%PDF'], 'report.pdf', { type: 'application/pdf' }))

    expect(await within(drawer).findByText('report.pdf')).toBeInTheDocument()
    expect(api.send).toHaveBeenCalledWith('POST', '/api/uploads', { filename: 'report.pdf', contentType: 'application/pdf', size: 4 })
    await waitFor(() => expect(within(drawer).queryByRole('progressbar')).not.toBeInTheDocument())
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))
    expect(api.send).toHaveBeenCalledWith(
      'POST',
      '/api/send',
      expect.objectContaining({ attachments: [{ uploadId: UPLOAD_ID, filename: 'report.pdf', contentType: 'application/pdf' }] }),
      SEND_KEY,
    )
  })

  it('refuses a file SES will not send, before uploading it', async () => {
    const { api, drawer } = await newMessage()

    attach(drawer, new File(['MZ'], 'setup.exe', { type: 'application/octet-stream' }))

    expect(await within(drawer).findByText('Files of type .exe cannot be sent: setup.exe')).toBeInTheDocument()
    expect(api.send).not.toHaveBeenCalledWith('POST', '/api/uploads', expect.anything())
  })

  it('says when a file could not be uploaded, and sends only once it is taken off', async () => {
    const { user, drawer } = await newMessage(
      renderAt('/mail/inbox', fakeApi(routes({ 'POST /api/uploads': new ApiError(400, 'invalid_file', 'attachment name: has a control character') }))),
    )
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'carol@example.org')

    attach(drawer, new File(['x'], 'odd.txt', { type: 'text/plain' }))
    expect(await within(drawer).findByRole('alert')).toHaveTextContent('odd.txt: This file cannot be attached: attachment name: has a control character.')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))
    expect(await within(drawer).findByText(/Remove the files that could not be uploaded/)).toBeInTheDocument()

    await user.click(within(drawer).getByRole('button', { name: 'Remove odd.txt' }))
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))
    expect(await screen.findByText('Message sent')).toBeInTheDocument()
  })

  it("forwards the original's files, less any taken off", async () => {
    const user = userEvent.setup()
    const api = renderAt('/mail/inbox/2', fakeApi(routes({ '/api/messages/inbox/2': { data: { message: MESSAGE, body: FILES_BODY }, meta: {} } })))
    const forward = await screen.findByRole('button', { name: 'Forward' })
    await waitFor(() => expect(forward).toBeEnabled())
    await user.click(forward)
    const drawer = await composeDrawer('Forward')

    // An inline image belongs to the original's layout, not to the files sent on.
    expect(within(drawer).getByText('report.pdf')).toBeInTheDocument()
    expect(within(drawer).queryByText('logo.png')).not.toBeInTheDocument()
    await user.click(within(drawer).getByRole('button', { name: 'Remove notes.txt' }))
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'carol@example.org')
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    expect(api.send).toHaveBeenCalledWith(
      'POST',
      '/api/send',
      expect.objectContaining({ forward: { folder: 'inbox', uid: 2, parts: ['2'] } }),
      SEND_KEY,
    )
  })

  it('keeps the files in the draft, then names them as parts of it instead of uploading them again (#86)', async () => {
    const api = fakeApi(routes({ 'POST /api/uploads': TICKET }))
    api.send.mockImplementation(async (method: string, path: string, body: Record<string, unknown>) => {
      if (method === 'POST' && path === '/api/uploads') {
        return TICKET
      }
      if (method === 'POST' && path === '/api/drafts') {
        return { data: { uid: 31, modseq: 2, attachments: [{ part: '2', filename: 'report.pdf', contentType: 'application/pdf', size: 4 }] }, meta: {} }
      }
      throw new ApiError(404, 'not_found', `${method} ${path} ${JSON.stringify(body)}`)
    })
    const { user, drawer } = await newMessage(renderAt('/mail/inbox', api))
    attach(drawer, new File(['%PDF'], 'report.pdf', { type: 'application/pdf' }))
    await within(drawer).findByText('report.pdf')
    await user.type(within(drawer).getByRole('textbox', { name: 'Subject' }), 'Report')

    await user.click(within(drawer).getByRole('button', { name: 'Close' }))

    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New message' })).not.toBeInTheDocument())
    const saves = api.send.mock.calls.filter((c: unknown[]) => c[1] === '/api/drafts')
    expect(saves).toHaveLength(1)
    expect(saves[0]?.[2]).toMatchObject({ subject: 'Report', attachments: [{ uploadId: UPLOAD_ID, filename: 'report.pdf' }] })
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  })

  it('says why an upload failed in the app’s words, by the error’s name', async () => {
    const { putFile } = await import('../api/upload')
    vi.mocked(putFile).mockRejectedValueOnce(Object.assign(new Error('raw text'), { name: 'UploadOffline' }))
    const { drawer } = await newMessage()

    attach(drawer, new File(['%PDF'], 'report.pdf', { type: 'application/pdf' }))

    expect(await within(drawer).findByRole('alert')).toHaveTextContent('report.pdf: The file could not be uploaded. Check your connection.')
  })

  it('uploads a failed file again on Retry', async () => {
    const api = fakeApi(routes({ 'POST /api/uploads': TICKET }))
    api.send.mockRejectedValueOnce(new ApiError(503, 'unavailable', 'try again'))
    const { user, drawer } = await newMessage(renderAt('/mail/inbox', api))

    attach(drawer, new File(['%PDF'], 'report.pdf', { type: 'application/pdf' }))
    expect(await within(drawer).findByRole('alert')).toHaveTextContent('report.pdf')
    await user.click(within(drawer).getByRole('button', { name: 'Upload report.pdf again' }))

    await waitFor(() => expect(within(drawer).queryByRole('alert')).not.toBeInTheDocument())
    expect(api.send.mock.calls.filter((call) => call[1] === '/api/uploads')).toHaveLength(2)
  })

  it('retries a send with the same files under the same key', async () => {
    const api = fakeApi(routes({ 'POST /api/uploads': TICKET }))
    const { user, drawer } = await newMessage(renderAt('/mail/inbox', api))
    await user.type(within(drawer).getByRole('textbox', { name: 'To' }), 'carol@example.org')
    attach(drawer, new File(['%PDF'], 'report.pdf', { type: 'application/pdf' }))
    await waitFor(() => expect(within(drawer).queryByRole('progressbar')).not.toBeInTheDocument())
    api.send.mockRejectedValueOnce(new ApiError(0, 'unreachable_write', 'no answer'))

    await user.click(within(drawer).getByRole('button', { name: 'Send' }))
    await within(drawer).findByText(/Could not reach/)
    await user.click(within(drawer).getByRole('button', { name: 'Send' }))

    expect(await screen.findByText('Message sent')).toBeInTheDocument()
    const keys = api.send.mock.calls.filter((call) => call[1] === '/api/send').map((call) => call[3]?.idempotencyKey)
    expect(keys).toHaveLength(2)
    expect(keys[0]).toBe(keys[1])
  })
})

