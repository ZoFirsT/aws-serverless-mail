import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { FluentProvider, webLightTheme } from '@fluentui/react-components'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiProvider } from '../api/ApiContext'
import { ApiError } from '../api/client'
import { SHORTCUTS_KEY } from '../shell/useShortcutsEnabled'
import { fakeApi } from '../test/fakes'
import { MailPage } from './MailPage'

const openDownload = vi.hoisted(() => vi.fn())
vi.mock('../browser', () => ({ openDownload }))

const FOLDERS = {
  data: [
    { id: 'inbox', name: 'Inbox', role: 'inbox', total: 2, unseen: 1, sizeBytes: 10 },
    { id: 'junk', name: 'Junk', role: 'junk', total: 0, unseen: 0, sizeBytes: 0 },
  ],
  meta: {},
}

function message(uid: number, subject: string, flags: string[] = []) {
  return {
    folder: 'inbox',
    uid,
    threadId: `t${uid}`,
    internalDate: '2026-12-13T09:30:00+07:00',
    size: 1200,
    subject,
    from: [{ name: 'Alice', email: 'alice@example.org' }],
    to: [{ email: 'hello@example.net' }],
    snippet: `snippet ${uid}`,
    hasAttachments: uid === 2,
    flags,
    modseq: uid,
  }
}

const BODY = { subject: 'Lunch', text: 'plain', html: '<p>See you <img src="https://tracker.example/p.gif"></p>', attachments: [] }

function routes(overrides: Record<string, unknown> = {}) {
  return {
    '/api/folders': FOLDERS,
    '/api/folders/inbox/messages?limit=50': { data: [message(2, 'Lunch'), message(1, 'Welcome', ['\\Seen'])], meta: {} },
    '/api/folders/junk/messages?limit=50': { data: [], meta: {} },
    '/api/messages/inbox/2': { data: { message: message(2, 'Lunch'), body: BODY }, meta: {} },
    '/api/messages/inbox/2/raw': { data: { url: 'https://s3.example/raw', expiresIn: 300 }, meta: {} },
    ...overrides,
  } as Parameters<typeof fakeApi>[0]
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

describe('MailPage', () => {
  afterEach(() => {
    openDownload.mockReset()
    localStorage.clear()
  })

  it('lists the folders with their unread counts, inbox first', async () => {
    renderAt('/')

    const nav = await screen.findByRole('navigation', { name: 'Folders' })
    expect(within(nav).queryAllByRole('navigation')).toHaveLength(0)
    expect(nav.parentElement?.closest('nav, [role="navigation"]')).toBeNull()
    const inbox = await within(nav).findByRole('link', { name: /Inbox/ })
    expect(inbox).toHaveTextContent('1')
    expect(within(nav).getByRole('link', { name: /Junk/ })).toBeInTheDocument()
  })

  it('gives the folder’s search and list keys of their own', async () => {
    // React reports two siblings with one key as an error, and may drop one.
    const errors = vi.spyOn(console, 'error').mockImplementation(() => {})
    renderAt('/mail/inbox')

    await within(await screen.findByRole('list', { name: 'Messages in Inbox' })).findAllByRole('link')

    const duplicates = errors.mock.calls.filter((call) => String(call[0]).includes('same key'))
    errors.mockRestore()
    expect(duplicates).toEqual([])
  })

  it('says above Junk, not above the inbox, that old mail is deleted', async () => {
    const note = 'Messages here are deleted for good after 30 days.'
    renderAt('/mail/inbox', fakeApi(routes({ '/api/folders/junk/messages?limit=50': { data: [{ ...message(1, 'Win a prize'), folder: 'junk' }], meta: {} } })))

    await screen.findByRole('link', { name: /Lunch/ })
    expect(screen.queryByText(note)).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('link', { name: /Junk/ }))

    expect(await screen.findByText(note)).toBeInTheDocument()
  })

  it('lists the messages of the open folder, unread ones marked', async () => {
    renderAt('/mail/inbox')

    const list = await screen.findByRole('list', { name: 'Messages in Inbox' })
    const rows = await within(list).findAllByRole('link')
    expect(rows.map((r) => r.getAttribute('aria-label'))).toEqual([
      'Unread. From Alice. Lunch. Has attachments.',
      'From Alice. Welcome.',
    ])
    expect(rows[0]).toHaveAttribute('href', '/mail/inbox/2')
    expect(within(list).getAllByRole('listitem')[1]).toHaveAttribute('aria-posinset', '2')
  })

  it('lists mail by its date, also when an older message was moved in last', async () => {
    const movedIn = { ...message(9, 'From last week', ['\\Seen']), internalDate: '2026-12-06T08:00:00+07:00' }
    renderAt('/mail/inbox', fakeApi(routes({ '/api/folders/inbox/messages?limit=50': { data: [movedIn, message(2, 'Lunch')], meta: {} } })))

    const rows = await within(await screen.findByRole('list', { name: 'Messages in Inbox' })).findAllByRole('link')

    expect(rows.map((r) => r.getAttribute('href'))).toEqual(['/mail/inbox/2', '/mail/inbox/9'])
  })

  it.each(['sent', 'drafts'])('shows in %s who each message is to, not that it is from me', async (folder) => {
    const mine = { folder, from: [{ email: 'hello@example.net' }], flags: ['\\Seen'] }
    const list = [
      { ...message(3, 'Report'), ...mine, to: [{ name: 'Bob', email: 'bob@example.org' }, { email: 'carol@example.org' }] },
      { ...message(1, 'Nobody yet'), ...mine, to: [] },
    ]
    renderAt(`/mail/${folder}`, fakeApi(routes({ [`/api/folders/${folder}/messages?limit=50`]: { data: list, meta: {} } })))

    expect(await screen.findByText('To: Bob, carol@example.org')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /^To Bob, carol@example\.org\. Report\./ })).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: 'Select Report, to Bob, carol@example.org' })).toBeInTheDocument()
    expect(screen.getByText('(no recipient in To)')).toBeInTheDocument()
    expect(screen.queryByText('hello@example.net')).not.toBeInTheDocument()
  })

  it('opens a message in a sandboxed pane that blocks remote images until asked', async () => {
    renderAt('/mail/inbox')

    await userEvent.click(await screen.findByRole('link', { name: /Lunch/ }))

    expect(await screen.findByRole('heading', { name: 'Lunch', level: 2 })).toBeInTheDocument()
    expect(window.location.pathname).toBe('/mail/inbox/2')
    const frame = screen.getByTitle('Message content')
    expect(frame).toHaveAttribute('sandbox', 'allow-popups allow-popups-to-escape-sandbox')
    expect(frame.getAttribute('srcdoc')).toContain("img-src data: cid:;")

    await userEvent.click(screen.getByRole('button', { name: 'Show images' }))

    expect(screen.getByTitle('Message content').getAttribute('srcdoc')).toContain('img-src data: cid: https:')
  })

  it('opens a message from the keyboard and closes it again', async () => {
    renderAt('/mail/inbox')
    const row = await screen.findByRole('link', { name: /Lunch/ })

    row.focus()
    await userEvent.keyboard('{Enter}')
    await userEvent.click(await screen.findByRole('button', { name: 'Close message' }))

    expect(window.location.pathname).toBe('/mail/inbox')
    expect(screen.getByText('Select a message to read it.')).toBeInTheDocument()
  })

  it('says so when the original cannot be downloaded', async () => {
    renderAt('/mail/inbox/2', fakeApi(routes({ '/api/messages/inbox/2/raw': new ApiError(500, 'internal', 'boom') })))

    await userEvent.click(await screen.findByRole('button', { name: 'Download original' }))

    expect(await screen.findByText('Could not download the original message. Try again.')).toBeInTheDocument()
    expect(openDownload).not.toHaveBeenCalled()
  })

  it('downloads the original message through a short-lived link', async () => {
    renderAt('/mail/inbox/2')

    await userEvent.click(await screen.findByRole('button', { name: 'Download original' }))

    expect(openDownload).toHaveBeenCalledWith('https://s3.example/raw')
  })

  it("downloads a message's attachment through a short-lived link", async () => {
    const withFile = { ...BODY, attachments: [{ part: '2', filename: 'report.pdf', contentType: 'application/pdf', size: 2048 }] }
    renderAt(
      '/mail/inbox/2',
      fakeApi(
        routes({
          '/api/messages/inbox/2': { data: { message: message(2, 'Lunch'), body: withFile }, meta: {} },
          '/api/messages/inbox/2/parts/2': { data: { url: 'https://s3.example/part', expiresIn: 300 }, meta: {} },
        }),
      ),
    )

    await userEvent.click(await screen.findByRole('button', { name: 'Download report.pdf, 2 KB' }))

    expect(openDownload).toHaveBeenCalledWith('https://s3.example/part')
  })

  it('shows the images inside a message, and lists those it does not refer to or cannot get', async () => {
    const inline = (part: string, contentId: string) => ({ part, contentId, filename: `${contentId}.png`, contentType: 'image/png', inline: true, size: 2048 })
    const body = {
      ...BODY,
      html: '<p>Our logo <img src="cid:logo"> and <img src="cid:broken"></p>',
      attachments: [inline('2', 'logo'), inline('3', 'broken'), inline('4', 'photo')],
    }
    renderAt(
      '/mail/inbox/2',
      fakeApi(
        routes({
          '/api/messages/inbox/2': { data: { message: message(2, 'Lunch'), body }, meta: {} },
          '/api/messages/inbox/2/parts/2': { data: { url: 'https://s3.example/logo', expiresIn: 300 }, meta: {} },
          '/api/messages/inbox/2/parts/3': new ApiError(404, 'not_found', 'no such attachment'),
        }),
      ),
    )

    await waitFor(() => expect(screen.getByTitle('Message content').getAttribute('srcdoc')).toContain('src="https://s3.example/logo"'))
    expect(screen.getByTitle('Message content').getAttribute('srcdoc')).toContain('src="cid:broken"')
    expect(screen.getByRole('button', { name: 'Download photo.png, 2 KB' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Download broken.png, 2 KB' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Download logo/ })).not.toBeInTheDocument()
  })

  it('gets new links with the remote images, and reloads the message once', async () => {
    const body = {
      ...BODY,
      html: '<p><img src="cid:logo"><img src="https://example.org/p.gif"></p>',
      attachments: [{ part: '2', contentId: 'logo', filename: 'logo.png', contentType: 'image/png', inline: true, size: 2048 }],
    }
    const links = ['https://s3.example/first', 'https://s3.example/second']
    const api = fakeApi(routes({ '/api/messages/inbox/2': { data: { message: message(2, 'Lunch'), body }, meta: {} } }))
    const get = api.get
    api.get = vi.fn(async (path: string, signal?: AbortSignal) =>
      path.endsWith('/parts/2') ? { data: { url: links.shift() }, meta: {} } : get(path, signal),
    ) as typeof api.get
    renderAt('/mail/inbox/2', api)
    const frame = await screen.findByTitle('Message content')
    await waitFor(() => expect(frame.getAttribute('srcdoc')).toContain('https://s3.example/first'))
    const seen = new Set<string | null>()
    const observer = new MutationObserver(() => seen.add(frame.getAttribute('srcdoc')))
    observer.observe(frame, { attributes: true, attributeFilter: ['srcdoc'] })

    await userEvent.click(screen.getByRole('button', { name: 'Show images' }))

    await waitFor(() => expect(frame.getAttribute('srcdoc')).toContain('https://s3.example/second'))
    expect(frame.getAttribute('srcdoc')).toContain('img-src data: cid: https:')
    expect(seen.size).toBe(1)
    observer.disconnect()
  })

  it('says so when an attachment cannot be downloaded', async () => {
    const withFile = { ...BODY, attachments: [{ part: '2', filename: 'report.pdf', contentType: 'application/pdf', size: 2048 }] }
    renderAt(
      '/mail/inbox/2',
      fakeApi(
        routes({
          '/api/messages/inbox/2': { data: { message: message(2, 'Lunch'), body: withFile }, meta: {} },
          '/api/messages/inbox/2/parts/2': new ApiError(404, 'not_found', 'no such attachment'),
        }),
      ),
    )

    await userEvent.click(await screen.findByRole('button', { name: 'Download report.pdf, 2 KB' }))

    expect(await screen.findByText('Could not download report.pdf. Try again.')).toBeInTheDocument()
    expect(openDownload).not.toHaveBeenCalled()
  })

  it('points to the original when an attachment cannot be taken out of it', async () => {
    const withFile = { ...BODY, attachments: [{ part: '2', filename: 'huge.zip', contentType: 'application/zip', size: 2048 }] }
    renderAt(
      '/mail/inbox/2',
      fakeApi(
        routes({
          '/api/messages/inbox/2': { data: { message: message(2, 'Lunch'), body: withFile }, meta: {} },
          '/api/messages/inbox/2/parts/2': new ApiError(422, 'cannot_extract', 'this attachment cannot be taken out of the message'),
        }),
      ),
    )

    await userEvent.click(await screen.findByRole('button', { name: 'Download huge.zip, 2 KB' }))

    expect(await screen.findByText('huge.zip cannot be downloaded on its own. Download the original message instead.')).toBeInTheDocument()
  })

  it('switches folders from the navigation', async () => {
    renderAt('/mail/inbox')

    await userEvent.click(await screen.findByRole('link', { name: /Junk/ }))

    expect(await screen.findByText('No messages in this folder.')).toBeInTheDocument()
    expect(window.location.pathname).toBe('/mail/junk')
  })

  it('loads older messages on request', async () => {
    const api = fakeApi(
      routes({
        '/api/folders/inbox/messages?limit=50': { data: [message(2, 'Lunch')], meta: { nextCursor: '2' } },
        '/api/folders/inbox/messages?limit=50&cursor=2': { data: [message(1, 'Welcome')], meta: {} },
      }),
    )
    renderAt('/mail/inbox', api)

    await userEvent.click(await screen.findByRole('button', { name: 'Load older messages' }))

    expect(await screen.findByRole('link', { name: /Welcome/ })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Load older messages' })).toBeNull()
  })

  it('keeps the loaded messages when older ones fail to load, and retries just that page', async () => {
    const api = fakeApi(
      routes({
        '/api/folders/inbox/messages?limit=50': { data: [message(2, 'Lunch')], meta: { nextCursor: '2' } },
        '/api/folders/inbox/messages?limit=50&cursor=2': new ApiError(503, 'unavailable', 'try again later'),
      }),
    )
    renderAt('/mail/inbox', api)

    await userEvent.click(await screen.findByRole('button', { name: 'Load older messages' }))

    expect(await screen.findByText('The mail service is not available. Try again later.')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Lunch/ })).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(api.get.mock.calls.filter(([path]) => path === '/api/folders/inbox/messages?limit=50')).toHaveLength(1)
  })

  it('says so when the folders cannot load', async () => {
    renderAt('/mail/inbox', fakeApi(routes({ '/api/folders': new ApiError(503, 'unavailable', 'folders are down') })))

    expect(await screen.findByText('The mail service is not available. Try again later.')).toBeInTheDocument()
  })

  it('explains when a body is too large to show', async () => {
    renderAt(
      '/mail/inbox/2',
      fakeApi(routes({ '/api/messages/inbox/2': { data: { message: message(2, 'Lunch'), body: null }, meta: { bodyTooLarge: true } } })),
    )

    expect(await screen.findByText(/too large to show here/)).toBeInTheDocument()
  })

  it('shows an error with a retry when the list cannot load', async () => {
    const api = fakeApi(routes({ '/api/folders/inbox/messages?limit=50': new ApiError(503, 'unavailable', 'try again later') }))
    renderAt('/mail/inbox', api)

    expect(await screen.findByText('The mail service is not available. Try again later.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
  })

  it('searches the folder, keeps the search in the address, and opens a result', async () => {
    const user = userEvent.setup()
    const api = renderAt(
      '/mail/inbox',
      fakeApi(routes({ '/api/folders/inbox/search?q=Lunch&limit=50': { data: [message(2, 'Lunch')], meta: { scanned: 2 } } })),
    )

    await user.type(await screen.findByRole('searchbox', { name: 'Search Inbox' }), 'Lunch{Enter}')

    const results = await screen.findByRole('list', { name: 'Search results in Inbox' })
    expect(within(results).getAllByRole('listitem')).toHaveLength(1)
    expect(window.location.pathname + window.location.search).toBe('/mail/inbox?q=Lunch')
    expect(api.get).toHaveBeenCalledWith('/api/folders/inbox/search?q=Lunch&limit=50', expect.anything())
    await user.click(within(results).getByRole('link', { name: /Lunch/ }))
    expect(window.location.pathname + window.location.search).toBe('/mail/inbox/2?q=Lunch')
  })

  it('says when nothing matches, and goes back to the folder when the search is cleared', async () => {
    const user = userEvent.setup()
    renderAt('/mail/inbox?q=zebra', fakeApi(routes({ '/api/folders/inbox/search?q=zebra&limit=50': { data: [], meta: { scanned: 2 } } })))

    expect(await screen.findByText('No messages in Inbox match “zebra”.')).toBeInTheDocument()
    await user.clear(screen.getByRole('searchbox', { name: 'Search Inbox' }))
    await user.keyboard('{Enter}')

    expect(window.location.pathname + window.location.search).toBe('/mail/inbox')
    expect(await screen.findByRole('list', { name: 'Messages in Inbox' })).toBeInTheDocument()
  })

  it('goes on searching older mail when the newest held no match', async () => {
    const user = userEvent.setup()
    const api = renderAt(
      '/mail/inbox?q=invoice',
      fakeApi(
        routes({
          '/api/folders/inbox/search?q=invoice&limit=50': { data: [], meta: { scanned: 2000, nextCursor: '400' } },
          '/api/folders/inbox/search?q=invoice&limit=50&cursor=400': { data: [message(1, 'Invoice')], meta: { scanned: 400 } },
        }),
      ),
    )

    await user.click(await screen.findByRole('button', { name: 'Search older messages' }))

    expect(await screen.findByText('Invoice')).toBeInTheDocument()
    expect(api.get).toHaveBeenCalledWith('/api/folders/inbox/search?q=invoice&limit=50&cursor=400', expect.anything())
  })

  it('takes a deleted message out of the search results', async () => {
    const user = userEvent.setup()
    renderAt(
      '/mail/inbox/2?q=lunch',
      fakeApi(
        routes({
          '/api/folders/inbox/search?q=lunch&limit=50': { data: [message(2, 'Lunch')], meta: { scanned: 2 } },
          'DELETE /api/messages/inbox/2': { data: null, meta: {} },
          'PATCH /api/messages/inbox/2': { data: message(2, 'Lunch', ['\\Seen']), meta: {} },
        }),
      ),
    )
    expect(await screen.findByRole('status')).toHaveTextContent('1 message found')

    await user.click(await screen.findByRole('button', { name: 'Delete' }))

    expect(await screen.findByText('No messages in Inbox match “lunch”.')).toBeInTheDocument()
  })

  it('moves around with the keyboard: / searches, g then a folder key goes there', async () => {
    const user = userEvent.setup()
    renderAt('/mail/inbox', fakeApi(routes({ '/api/folders/sent/messages?limit=50': { data: [], meta: {} } })))
    await screen.findByRole('list', { name: 'Messages in Inbox' })

    await user.keyboard('/')
    expect(screen.getByRole('searchbox', { name: 'Search Inbox' })).toHaveFocus()

    // Typed into the box, the keys are text, not shortcuts.
    await user.keyboard('gs')
    expect(screen.getByRole('searchbox', { name: 'Search Inbox' })).toHaveValue('gs')
    expect(window.location.pathname).toBe('/mail/inbox')

    await user.click(screen.getByRole('heading', { name: 'Inbox' }))
    await user.keyboard('gs')
    expect(window.location.pathname).toBe('/mail/sent')
  })

  it('lists the shortcuts on ?', async () => {
    const user = userEvent.setup()
    renderAt('/mail/inbox')
    await screen.findByRole('list', { name: 'Messages in Inbox' })

    await user.keyboard('?')

    const help = await screen.findByRole('dialog', { name: 'Keyboard shortcuts' })
    expect(within(help).getByText('Search this folder')).toBeInTheDocument()
    expect(within(help).getByText('Select the message in focus (Space works too)')).toBeInTheDocument()
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('dialog', { name: 'Keyboard shortcuts' })).not.toBeInTheDocument()
  })

  it('gives focus back to where ? was pressed when the shortcuts close', async () => {
    const user = userEvent.setup()
    renderAt('/mail/inbox')
    const first = (await within(await screen.findByRole('list', { name: 'Messages in Inbox' })).findAllByRole('link'))[0]
    first?.focus()

    await user.keyboard('?')
    await screen.findByRole('dialog', { name: 'Keyboard shortcuts' })
    await user.keyboard('{Escape}')

    await waitFor(() => expect(screen.queryByRole('dialog', { hidden: true })).not.toBeInTheDocument())
    expect(first).toHaveFocus()
  })

  describe('several messages at once (#75)', () => {
    it('marks the selected messages read in one request and says so', async () => {
      const user = userEvent.setup()
      const api = renderAt('/mail/inbox', fakeApi(routes({
        'POST /api/messages/inbox/bulk': {
          data: { done: [{ uid: 2, message: { ...message(2, 'Lunch', ['\\Seen']), modseq: 20 } }], failed: [] },
          meta: {},
        },
      })))

      await user.click(await screen.findByRole('checkbox', { name: 'Select Lunch, from Alice' }))
      const bar = screen.getByRole('toolbar', { name: 'Message selection' })
      expect(within(bar).getByText('1 selected')).toBeInTheDocument()
      await user.click(within(bar).getByRole('button', { name: 'Mark read' }))

      expect(api.send).toHaveBeenCalledWith('POST', '/api/messages/inbox/bulk', { uids: [2], action: 'flags', seen: true })
      expect(await screen.findByRole('status')).toHaveTextContent('1 message changed.')
      const list = screen.getByRole('list', { name: 'Messages in Inbox' })
      expect(within(list).queryByRole('link', { name: /^Unread/ })).not.toBeInTheDocument()
    })

    // The bar came with the first tick and pushed the rows down, so a quick
    // second tick hit the wrong row (#114).
    it('keeps the bar in its place with nothing selected, offering only to select', async () => {
      const user = userEvent.setup()
      renderAt('/mail/inbox')

      const bar = await screen.findByRole('toolbar', { name: 'Message selection' })
      expect(within(bar).getAllByRole('button').map((b) => b.getAttribute('aria-label'))).toEqual(['Select all shown'])
      await user.click(within(bar).getByRole('button', { name: 'Select all shown' }))

      expect(screen.getByRole('toolbar', { name: 'Message selection' })).toBe(bar)
      expect(within(bar).getByText('2 selected')).toBeInTheDocument()
      expect(within(bar).getByRole('button', { name: 'Select all shown' })).toHaveFocus()
    })

    it('keeps focus on the list when the selection is cleared', async () => {
      const user = userEvent.setup()
      renderAt('/mail/inbox')

      await user.click(await screen.findByRole('checkbox', { name: 'Select Lunch, from Alice' }))
      await user.click(screen.getByRole('button', { name: 'Clear selection' }))

      expect(screen.queryByRole('button', { name: 'Clear selection' })).not.toBeInTheDocument()
      await waitFor(() => expect(screen.getByRole('list', { name: 'Messages in Inbox' })).toHaveFocus())
    })

    it('selects from the keyboard with Space or x, with one tab stop in each row', async () => {
      const user = userEvent.setup()
      renderAt('/mail/inbox')
      const list = await screen.findByRole('list', { name: 'Messages in Inbox' })
      const [first, second] = await within(list).findAllByRole('link')
      const status = screen.getByRole('status')
      expect(status).toBeEmptyDOMElement()
      const box = screen.getByRole('checkbox', { name: 'Select Lunch, from Alice' })

      first!.focus()
      await user.tab()
      expect(second).toHaveFocus()
      await user.tab({ shift: true })
      expect(first).toHaveFocus()

      await user.keyboard(' ')
      expect(box).toBeChecked()
      expect(first).toHaveAccessibleName(/Selected\.$/)
      // Said by a region that was there before, so a screen reader hears it.
      expect(status).toHaveTextContent('1 selected')
      await user.keyboard('x')
      expect(box).not.toBeChecked()
      expect(first).toHaveAccessibleName(/Has attachments\.$/)
      expect(status).toHaveTextContent('0 selected')
      expect(first).toHaveFocus()
      expect(window.location.pathname).toBe('/mail/inbox')
    })

    it('keeps Space when the single-key shortcuts are off, and drops x', async () => {
      localStorage.setItem(SHORTCUTS_KEY, 'off')
      const user = userEvent.setup()
      renderAt('/mail/inbox')
      const list = await screen.findByRole('list', { name: 'Messages in Inbox' })
      const box = screen.getByRole('checkbox', { name: 'Select Lunch, from Alice' })
      ;(await within(list).findAllByRole('link'))[0]!.focus()

      await user.keyboard('x')
      expect(box).not.toBeChecked()
      await user.keyboard(' ')
      expect(box).toBeChecked()
    })

    it('takes the same keys on a Thai keyboard', async () => {
      renderAt('/mail/inbox')
      const list = await screen.findByRole('list', { name: 'Messages in Inbox' })
      const box = screen.getByRole('checkbox', { name: 'Select Lunch, from Alice' })
      const link = (await within(list).findAllByRole('link'))[0]!

      fireEvent.keyDown(link, { key: 'ป', code: 'KeyX' })
      expect(box).toBeChecked()
      fireEvent.keyDown(link, { key: 'ฝ', code: 'Slash' })
      expect(screen.getByRole('searchbox', { name: 'Search Inbox' })).toHaveFocus()
    })

    it('takes the other shortcuts again after a click on a box', async () => {
      const user = userEvent.setup()
      renderAt('/mail/inbox')

      await user.click(await screen.findByRole('checkbox', { name: 'Select Lunch, from Alice' }))
      await user.keyboard('/')

      expect(screen.getByRole('searchbox', { name: 'Search Inbox' })).toHaveFocus()
    })

    it('moves every selected message and puts focus back on the list', async () => {
      const user = userEvent.setup()
      const api = renderAt('/mail/inbox', fakeApi(routes({
        'POST /api/messages/inbox/bulk': {
          data: { done: [{ uid: 2, message: { ...message(9, 'Lunch'), folder: 'junk', modseq: 30 } }], failed: [] },
          meta: {},
        },
      })))

      await user.click(await screen.findByRole('checkbox', { name: 'Select Lunch, from Alice' }))
      await user.click(screen.getByRole('button', { name: 'Move to' }))
      await user.click(await screen.findByRole('menuitem', { name: 'Junk' }))

      expect(api.send).toHaveBeenCalledWith('POST', '/api/messages/inbox/bulk', { uids: [2], action: 'move', to: 'junk' })
      const list = screen.getByRole('list', { name: 'Messages in Inbox' })
      await waitFor(() => expect(within(list).queryByText('Lunch')).not.toBeInTheDocument())
      expect(screen.queryByRole('button', { name: 'Move to' })).not.toBeInTheDocument()
      await waitFor(() => expect(list).toHaveFocus())
    })

    it('closes the open message when it is moved with others, and says which failed', async () => {
      const user = userEvent.setup()
      renderAt('/mail/inbox/2', fakeApi(routes({
        'POST /api/messages/inbox/bulk': {
          data: { done: [{ uid: 2, message: { ...message(9, 'Lunch'), folder: 'junk', modseq: 30 } }], failed: [{ uid: 1, error: 'busy' }] },
          meta: {},
        },
      })))

      await user.click(await screen.findByRole('checkbox', { name: 'Select Lunch, from Alice' }))
      const bar = screen.getByRole('toolbar', { name: 'Message selection' })
      await user.click(within(bar).getByRole('button', { name: 'Select all shown' }))
      await user.click(within(bar).getByRole('button', { name: 'Move to' }))
      await user.click(await screen.findByRole('menuitem', { name: 'Junk' }))

      expect(await screen.findByRole('alert')).toHaveTextContent('1 message could not be changed. Try again.')
      await waitFor(() => expect(window.location.pathname).toBe('/mail/inbox'))
      expect(screen.getByText('Select a message to read it.')).toBeInTheDocument()
    })

    it('sends more than 50 in turn and counts a failed request with what was not done', async () => {
      const user = userEvent.setup()
      const many = Array.from({ length: 51 }, (_, i) => message(100 - i, `Note ${100 - i}`))
      const api = fakeApi(routes({
        '/api/folders/inbox/messages?limit=50': { data: many, meta: {} },
      }))
      api.send.mockImplementation(async (_method: string, _path: string, body: { uids: number[] }) => {
        if (body.uids.length === 50) {
          return { data: { done: body.uids.map((uid) => ({ uid })), failed: [] }, meta: {} }
        }
        throw new ApiError(503, 'unavailable', 'try again later')
      })
      renderAt('/mail/inbox', api)

      await user.click(await screen.findByRole('checkbox', { name: 'Select Note 100, from Alice' }))
      await user.click(screen.getByRole('button', { name: 'Select all shown' }))
      await user.click(screen.getByRole('button', { name: 'Delete' }))

      expect(await screen.findByRole('alert')).toHaveTextContent('1 message could not be changed. Try again.')
      expect(api.send).toHaveBeenCalledTimes(2)
      expect(api.send.mock.calls[1]?.[2]).toEqual({ uids: [50], action: 'delete' })
    })

    it('asks before deleting the selected messages in the trash for good, then focuses the empty folder', async () => {
      const user = userEvent.setup()
      const trash = { id: 'trash', name: 'Trash', role: 'trash', total: 1, unseen: 0, sizeBytes: 1 }
      const api = renderAt('/mail/trash', fakeApi(routes({
        '/api/folders': { data: [...FOLDERS.data, trash], meta: {} },
        '/api/folders/trash/messages?limit=50': { data: [{ ...message(4, 'Old'), folder: 'trash' }], meta: {} },
        'POST /api/messages/trash/bulk': { data: { done: [{ uid: 4 }], failed: [] }, meta: {} },
      })))

      await user.click(await screen.findByRole('checkbox', { name: 'Select Old, from Alice' }))
      await user.click(screen.getByRole('button', { name: 'Delete forever' }))
      const dialog = await screen.findByRole('alertdialog', { name: 'Delete 1 message for good?' })
      expect(api.send).not.toHaveBeenCalled()
      await user.click(within(dialog).getByRole('button', { name: 'Delete forever' }))

      expect(api.send).toHaveBeenCalledWith('POST', '/api/messages/trash/bulk', { uids: [4], action: 'delete' })
      const empty = await screen.findByText('No messages in this folder.')
      // The words stand under an icon; focus is on the two together.
      await waitFor(() => expect(empty.parentElement).toHaveFocus())
    })
  })
})
