import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import App from './App'
import { ApiError } from './api/client'
import { fakeApi, fakeAuth, fakeRecovery, fakeScreen } from './test/fakes'
import { fakePush, removePush } from './test/fakePush'
import { thisDeviceId } from './push'

describe('App', () => {
  afterEach(() => localStorage.clear())

  it('explains when the app cannot start', async () => {
    render(<App boot={vi.fn().mockRejectedValue(new Error('Could not load /config.json: HTTP 404'))} />)

    expect(await screen.findByRole('alert')).toHaveTextContent('Could not load /config.json: HTTP 404')
  })

  it('asks a signed-out visitor to sign in', async () => {
    const auth = fakeAuth({ isSignedIn: vi.fn().mockResolvedValue(false) })
    render(<App boot={vi.fn().mockResolvedValue({ auth, api: fakeApi({}) })} />)

    expect(await screen.findByRole('button', { name: 'Sign in' })).toBeInTheDocument()
  })

  it('asks for sign-in in Thai when Thai was chosen', async () => {
    localStorage.setItem('aws-serverless-mail.language', 'th')
    const auth = fakeAuth({ isSignedIn: vi.fn().mockResolvedValue(false) })
    render(<App boot={vi.fn().mockResolvedValue({ auth, api: fakeApi({}) })} />)

    expect(await screen.findByRole('button', { name: 'เข้าสู่ระบบ' })).toBeInTheDocument()
    expect(screen.getByLabelText('รหัสผ่าน')).toBeInTheDocument()
  })

  it('opens the mailbox for a signed-in user, who can sign out', async () => {
    const auth = fakeAuth()
    const api = fakeApi({
      '/api/me': { data: { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }, meta: {} },
      '/api/folders': { data: [], meta: {} },
      '/api/folders/inbox/messages?limit=50': { data: [], meta: {} },
    })
    render(<App boot={vi.fn().mockResolvedValue({ auth, api })} />)

    await userEvent.click(await screen.findByRole('button', { name: /hello@example\.net/ }))
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Sign out' }))

    expect(await screen.findByRole('button', { name: 'Sign in' })).toBeInTheDocument()
    expect(auth.signOut).toHaveBeenCalledOnce()
  })

  describe('notifications of new mail (#28)', () => {
    const PUSH_USER = 'aws-serverless-mail.push-user'
    const start = async () => {
      const auth = fakeAuth()
      const api = fakeApi({
        '/api/me': { data: { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }, meta: {} },
        '/api/folders': { data: [], meta: {} },
        '/api/folders/inbox/messages?limit=50': { data: [], meta: {} },
      })
      render(<App boot={vi.fn().mockResolvedValue({ auth, api })} />)
      return { auth, api, account: await screen.findByRole('button', { name: /hello@example\.net/ }) }
    }

    afterEach(() => {
      vi.unstubAllGlobals()
      removePush()
      window.history.replaceState(null, '', '/')
    })

    it('stop on this browser when the user signs out', async () => {
      localStorage.setItem(PUSH_USER, 'u1')
      const push = fakePush({ subscribed: true })
      const { account, api, auth } = await start()
      expect(push.isSubscribed()).toBe(true)
      const id = await thisDeviceId()

      await userEvent.click(account)
      await userEvent.click(await screen.findByRole('menuitem', { name: 'Sign out' }))

      expect(await screen.findByRole('button', { name: 'Sign in' })).toBeInTheDocument()
      expect(push.isSubscribed()).toBe(false)
      // The API hears of it while the session is still good.
      expect(api.send).toHaveBeenCalledWith('DELETE', `/api/settings/notifications/devices/${id}`)
      expect(api.send.mock.invocationCallOrder[0]).toBeLessThan(vi.mocked(auth.signOut).mock.invocationCallOrder[0]!)
    })

    it('do not hold up signing out when the network hangs', async () => {
      localStorage.setItem(PUSH_USER, 'u1')
      const push = fakePush({ subscribed: true })
      const { account, api } = await start()
      api.send.mockReturnValue(new Promise(() => undefined))

      await userEvent.click(account)
      await userEvent.click(await screen.findByRole('menuitem', { name: 'Sign out' }))

      expect(await screen.findByRole('button', { name: 'Sign in' })).toBeInTheDocument()
      expect(push.isSubscribed()).toBe(false)
    })

    it('go away once the app is looked at', async () => {
      const push = fakePush()
      await start()
      await waitFor(() => expect(push.shown.close).toHaveBeenCalled())
      push.shown.close.mockClear()
      act(() => void window.dispatchEvent(new Event('focus')))
      await waitFor(() => expect(push.shown.close).toHaveBeenCalled())
    })

    it('do not keep anyone from signing out', async () => {
      const push = fakePush({ subscribed: true })
      push.pushManager.getSubscription.mockRejectedValue(new Error('no push service'))
      const { auth, account } = await start()

      await userEvent.click(account)
      await userEvent.click(await screen.findByRole('menuitem', { name: 'Sign out' }))

      expect(await screen.findByRole('button', { name: 'Sign in' })).toBeInTheDocument()
      expect(auth.signOut).toHaveBeenCalledOnce()
    })

    it('stop when someone else signs in on this browser', async () => {
      localStorage.setItem(PUSH_USER, 'someone-else')
      const push = fakePush({ subscribed: true })
      await start()
      await waitFor(() => expect(push.isSubscribed()).toBe(false))
    })

    it('open their message in the open app', async () => {
      const push = fakePush({ subscribed: true })
      await start()
      act(() => push.say({ open: '/mail/inbox/7' }))
      expect(window.location.pathname).toBe('/mail/inbox/7')
    })

    it('are set up from the account menu', async () => {
      fakePush()
      const { account } = await start()
      await userEvent.click(account)
      await userEvent.click(await screen.findByRole('menuitem', { name: 'Notifications' }))
      expect(await screen.findByRole('dialog', { name: 'Notifications' })).toBeInTheDocument()
    })
  })

  describe('the folders on a narrow screen (#114)', () => {
    const FOLDERS = [
      { id: 'inbox', name: 'Inbox', role: 'inbox', total: 0, unseen: 0, sizeBytes: 0 },
      { id: 'junk', name: 'Junk', role: 'junk', total: 0, unseen: 0, sizeBytes: 0 },
    ]
    const start = () =>
      render(
        <App
          boot={vi.fn().mockResolvedValue({
            auth: fakeAuth(),
            api: fakeApi({
              '/api/me': { data: { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }, meta: {} },
              '/api/folders': { data: FOLDERS, meta: {} },
              '/api/folders/inbox/messages?limit=50': { data: [], meta: {} },
              '/api/folders/junk/messages?limit=50': { data: [], meta: {} },
            }),
          })}
        />,
      )

    afterEach(() => {
      vi.unstubAllGlobals()
      window.history.replaceState(null, '', '/')
    })

    it('stay closed until asked for, and close once one is chosen', async () => {
      fakeScreen({ narrow: true })
      start()
      const toggle = await screen.findByRole('button', { name: 'Folders' })
      expect(toggle).toHaveAttribute('aria-expanded', 'false')
      expect(screen.queryByRole('navigation', { name: 'Folders' })).not.toBeInTheDocument()

      await userEvent.click(toggle)
      const nav = await screen.findByRole('navigation', { name: 'Folders' })
      await userEvent.click(await within(nav).findByRole('link', { name: /Junk/ }))

      expect(window.location.pathname).toBe('/mail/junk')
      await waitFor(() => expect(screen.queryByRole('navigation', { name: 'Folders' })).not.toBeInTheDocument())
      await waitFor(() => expect(toggle).toHaveFocus())
    })

    it('do not open by themselves when the screen turns back to narrow', async () => {
      const resize = fakeScreen({ narrow: true })
      start()
      await userEvent.click(await screen.findByRole('button', { name: 'Folders' }))
      await screen.findByRole('navigation', { name: 'Folders' })

      act(() => resize({ narrow: false }))
      act(() => resize({ narrow: true }))

      await waitFor(() => expect(screen.queryByRole('navigation', { name: 'Folders' })).not.toBeInTheDocument())
      expect(screen.getByRole('button', { name: 'Folders' })).toHaveAttribute('aria-expanded', 'false')
    })

    it('are open on a wide screen, and follow the window when it changes', async () => {
      const resize = fakeScreen({ narrow: false })
      start()
      expect(await screen.findByRole('navigation', { name: 'Folders' })).toBeInTheDocument()

      act(() => resize({ narrow: true }))

      await waitFor(() => expect(screen.queryByRole('navigation', { name: 'Folders' })).not.toBeInTheDocument())
    })

    it('have the button that starts a message above them, and the search in the top bar, on a wide screen', async () => {
      fakeScreen({ narrow: false })
      start()

      const nav = await screen.findByRole('navigation', { name: 'Folders' })
      expect(within(nav).getByRole('button', { name: 'New message' })).toBeInTheDocument()
      expect(await within(screen.getByRole('banner')).findByRole('searchbox', { name: 'Search Inbox' })).toBeInTheDocument()
      expect(screen.getAllByRole('button', { name: 'New message' })).toHaveLength(1)
    })

    it('keep what is typed in the search when the window moves the box from the bar to the list', async () => {
      const resize = fakeScreen({ narrow: false })
      start()
      const inBar = await within(await screen.findByRole('banner')).findByRole('searchbox', { name: 'Search Inbox' })
      await userEvent.type(inBar, 'invoice')

      act(() => resize({ narrow: true }))

      const list = await screen.findByRole('region', { name: 'Inbox' })
      expect(await within(list).findByRole('searchbox', { name: 'Search Inbox' })).toHaveValue('invoice')
    })

    it('leave the button and the search to the list on a narrow screen, where they are closed', async () => {
      fakeScreen({ narrow: true })
      start()

      const list = await screen.findByRole('region', { name: 'Inbox' })
      expect(await within(list).findByRole('button', { name: 'New message' })).toBeInTheDocument()
      expect(within(list).getByRole('searchbox', { name: 'Search Inbox' })).toBeInTheDocument()
      expect(within(screen.getByRole('banner')).queryByRole('searchbox')).not.toBeInTheDocument()
    })
  })

  it('opens the security settings from the account menu', async () => {
    const api = fakeApi({
      '/api/me': { data: { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }, meta: {} },
      '/api/folders': { data: [], meta: {} },
      '/api/folders/inbox/messages?limit=50': { data: [], meta: {} },
    })
    render(<App boot={vi.fn().mockResolvedValue({ auth: fakeAuth(), api })} />)

    await userEvent.click(await screen.findByRole('button', { name: /hello@example\.net/ }))
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Security' }))

    expect(await screen.findByRole('dialog', { name: 'Security' })).toBeInTheDocument()
  })

  it('gives focus back to the account button when a panel from its menu closes', async () => {
    const api = fakeApi({
      '/api/me': { data: { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }, meta: {} },
      '/api/folders': { data: [], meta: {} },
      '/api/folders/inbox/messages?limit=50': { data: [], meta: {} },
    })
    render(<App boot={vi.fn().mockResolvedValue({ auth: fakeAuth(), api })} />)
    const account = await screen.findByRole('button', { name: /hello@example\.net/ })

    await userEvent.click(account)
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Security' }))
    const panel = await screen.findByRole('dialog', { name: 'Security' })
    await userEvent.click(within(panel).getByRole('button', { name: 'Close' }))

    // The menu item that opened it is gone; left on the page body, keyboard users lost their place (#114).
    await waitFor(() => expect(account).toHaveFocus())
  })

  it('opens the signature settings from the account menu', async () => {
    const api = fakeApi({
      '/api/me': { data: { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }, meta: {} },
      '/api/folders': { data: [], meta: {} },
      '/api/folders/inbox/messages?limit=50': { data: [], meta: {} },
      '/api/settings/signature': { data: { text: 'Hello' }, meta: {} },
    })
    render(<App boot={vi.fn().mockResolvedValue({ auth: fakeAuth(), api })} />)

    await userEvent.click(await screen.findByRole('button', { name: /hello@example\.net/ }))
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Signature' }))

    expect(await screen.findByRole('dialog', { name: 'Signature' })).toBeInTheDocument()
  })

  it('opens the sender name settings from the account menu', async () => {
    const api = fakeApi({
      '/api/me': { data: { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }, meta: {} },
      '/api/folders': { data: [], meta: {} },
      '/api/folders/inbox/messages?limit=50': { data: [], meta: {} },
      '/api/identities': { data: [{ address: 'hello@example.net', kind: 'mailbox' }], meta: {} },
    })
    render(<App boot={vi.fn().mockResolvedValue({ auth: fakeAuth(), api })} />)

    await userEvent.click(await screen.findByRole('button', { name: /hello@example\.net/ }))
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Sender name' }))

    expect(await screen.findByRole('dialog', { name: 'Sender name' })).toBeInTheDocument()
  })

  it('opens the automatic reply settings from the account menu', async () => {
    const api = fakeApi({
      '/api/me': { data: { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }, meta: {} },
      '/api/folders': { data: [], meta: {} },
      '/api/folders/inbox/messages?limit=50': { data: [], meta: {} },
      '/api/settings/vacation': { data: { enabled: false, subject: '', text: '' }, meta: {} },
    })
    render(<App boot={vi.fn().mockResolvedValue({ auth: fakeAuth(), api })} />)

    await userEvent.click(await screen.findByRole('button', { name: /hello@example\.net/ }))
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Automatic reply' }))

    expect(await screen.findByRole('dialog', { name: 'Automatic reply' })).toBeInTheDocument()
  })

  it('opens the forwarding settings from the account menu', async () => {
    const api = fakeApi({
      '/api/me': { data: { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }, meta: {} },
      '/api/folders': { data: [], meta: {} },
      '/api/folders/inbox/messages?limit=50': { data: [], meta: {} },
      '/api/settings/forwarding': { data: { verified: false, pending: false }, meta: {} },
    })
    render(<App boot={vi.fn().mockResolvedValue({ auth: fakeAuth(), api })} />)

    await userEvent.click(await screen.findByRole('button', { name: /hello@example\.net/ }))
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Forwarding' }))

    expect(await screen.findByRole('dialog', { name: 'Forwarding' })).toBeInTheDocument()
  })

  it('opens the password recovery settings from the account menu, where the platform has them', async () => {
    const api = fakeApi({
      '/api/me': { data: { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }, meta: {} },
      '/api/folders': { data: [], meta: {} },
      '/api/folders/inbox/messages?limit=50': { data: [], meta: {} },
      '/api/settings/recovery': { data: { verified: false, pending: false }, meta: {} },
    })
    const { unmount } = render(<App boot={vi.fn().mockResolvedValue({ auth: fakeAuth(), api, recovery: fakeRecovery() })} />)

    await userEvent.click(await screen.findByRole('button', { name: /hello@example\.net/ }))
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Password recovery' }))

    expect(await screen.findByRole('dialog', { name: 'Password recovery' })).toBeInTheDocument()

    unmount()
    api.get.mockClear()
    render(<App boot={vi.fn().mockResolvedValue({ auth: fakeAuth(), api })} />)
    await userEvent.click(await screen.findByRole('button', { name: /hello@example\.net/ }))
    expect(await screen.findByRole('menuitem', { name: 'Forwarding' })).toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: 'Password recovery' })).not.toBeInTheDocument()
    expect(api.get.mock.calls.map(([path]) => path)).not.toContain('/api/settings/recovery')
  })

  it('switches to dark mode from the account menu, and remembers it', async () => {
    const api = fakeApi({
      '/api/me': { data: { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }, meta: {} },
      '/api/folders': { data: [], meta: {} },
      '/api/folders/inbox/messages?limit=50': { data: [], meta: {} },
    })
    render(<App boot={vi.fn().mockResolvedValue({ auth: fakeAuth(), api })} />)

    await userEvent.click(await screen.findByRole('button', { name: /hello@example\.net/ }))
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Appearance' }))
    await userEvent.click(await screen.findByRole('menuitemradio', { name: 'Dark' }))

    expect(document.documentElement.style.colorScheme).toBe('dark')
    expect(localStorage.getItem('aws-serverless-mail.colorScheme')).toBe('dark')
  })

  it('speaks Thai once chosen from the account menu', async () => {
    const api = fakeApi({
      '/api/me': { data: { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }, meta: {} },
      '/api/folders': { data: [{ id: 'inbox', name: 'Inbox', role: 'inbox', total: 0, unseen: 0, sizeBytes: 0 }], meta: {} },
      '/api/folders/inbox/messages?limit=50': { data: [], meta: {} },
    })
    render(<App boot={vi.fn().mockResolvedValue({ auth: fakeAuth(), api })} />)

    await userEvent.click(await screen.findByRole('button', { name: /hello@example\.net/ }))
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Language' }))
    await userEvent.click(await screen.findByRole('menuitemradio', { name: 'ไทย' }))

    expect(await screen.findByRole('button', { name: 'เขียนเมล' })).toBeInTheDocument()
    expect(screen.getAllByText('กล่องจดหมายเข้า').length).toBeGreaterThan(0)
    expect(document.documentElement.lang).toBe('th')
  })

  it('turns the keyboard shortcuts off from the account menu, and they stay off', async () => {
    const api = fakeApi({
      '/api/me': { data: { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }, meta: {} },
      '/api/folders': { data: [], meta: {} },
      '/api/folders/inbox/messages?limit=50': { data: [], meta: {} },
    })
    render(<App boot={vi.fn().mockResolvedValue({ auth: fakeAuth(), api })} />)
    await userEvent.click(await screen.findByRole('button', { name: /hello@example\.net/ }))

    // While the menu is open, its keys are the menu's.
    await userEvent.keyboard('?')
    expect(screen.queryByRole('dialog', { name: 'Keyboard shortcuts' })).not.toBeInTheDocument()

    const toggle = await screen.findByRole('menuitemcheckbox', { name: 'Keyboard shortcuts' })
    expect(toggle).toHaveAttribute('aria-checked', 'true')
    await userEvent.click(toggle)
    await userEvent.keyboard('{Escape}')
    await userEvent.keyboard('?')

    expect(screen.queryByRole('dialog', { name: 'Keyboard shortcuts' })).not.toBeInTheDocument()
    expect(localStorage.getItem('aws-serverless-mail.shortcuts')).toBe('off')
  })

  it('returns to sign-in when the API no longer accepts the session', async () => {
    const expired = new ApiError(401, 'unauthorized', 'Sign in again.')
    const api = fakeApi({ '/api/me': expired, '/api/folders': expired, '/api/folders/inbox/messages?limit=50': expired })
    const auth = fakeAuth()
    render(<App boot={vi.fn().mockResolvedValue({ auth, api })} />)

    expect(await screen.findByRole('button', { name: 'Sign in' })).toBeInTheDocument()
    // Otherwise the stale tokens come back on reload and block the next sign-in.
    expect(auth.signOut).toHaveBeenCalledOnce()
  })

  describe('admin section', () => {
    const DOMAINS = { data: [{ name: 'example.net', status: 'ACTIVE', type: 'PRIMARY' }], meta: {} }

    function adminApi(role: string, extra: Parameters<typeof fakeApi>[0] = {}) {
      return fakeApi({
        '/api/me': { data: { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role }, meta: {} },
        '/api/folders': { data: [], meta: {} },
        '/api/folders/inbox/messages?limit=50': { data: [], meta: {} },
        '/api/admin/domains': DOMAINS,
        ...extra,
      })
    }

    it('lets an admin move between mail and admin', async () => {
      window.history.replaceState(null, '', '/')
      render(<App boot={vi.fn().mockResolvedValue({ auth: fakeAuth(), api: adminApi('DOMAIN_ADMIN') })} />)

      await userEvent.click(await screen.findByRole('link', { name: 'Admin' }))
      expect(await screen.findByRole('table', { name: 'Domains' })).toBeInTheDocument()
      expect(window.location.pathname).toBe('/admin')
      expect(screen.queryByRole('button', { name: 'Folders' })).not.toBeInTheDocument()

      await userEvent.click(screen.getByRole('link', { name: 'Mail' }))
      expect(await screen.findByRole('navigation', { name: 'Folders' })).toBeInTheDocument()
    })

    it('opens the admin section from its link', async () => {
      window.history.replaceState(null, '', '/admin')
      render(<App boot={vi.fn().mockResolvedValue({ auth: fakeAuth(), api: adminApi('SUPER_ADMIN') })} />)

      expect(await screen.findByRole('table', { name: 'Domains' })).toBeInTheDocument()
      expect(screen.getByRole('link', { name: 'Admin' })).toHaveAttribute('aria-current', 'page')
    })

    it('shows a user neither the admin link nor the admin section', async () => {
      window.history.replaceState(null, '', '/admin')
      const api = adminApi('USER')
      render(<App boot={vi.fn().mockResolvedValue({ auth: fakeAuth(), api })} />)

      expect(await screen.findByRole('navigation', { name: 'Folders' })).toBeInTheDocument()
      expect(screen.queryByRole('link', { name: 'Admin' })).not.toBeInTheDocument()
      expect(screen.queryByRole('navigation', { name: 'Sections' })).not.toBeInTheDocument()
      expect(api.get).not.toHaveBeenCalledWith('/api/admin/domains', expect.anything())
      expect(window.location.pathname).toBe('/mail/inbox')
    })

    it('explains when the account cannot be read on an admin link', async () => {
      window.history.replaceState(null, '', '/admin')
      const api = adminApi('SUPER_ADMIN', { '/api/me': new ApiError(403, 'account_inactive', 'this account cannot use the API') })
      render(<App boot={vi.fn().mockResolvedValue({ auth: fakeAuth(), api })} />)

      expect(await screen.findByText(/This account is suspended or not set up/)).toBeInTheDocument()
      expect(screen.queryByRole('table', { name: 'Domains' })).not.toBeInTheDocument()
    })

    it('returns to sign-in when a change is refused because the session ended', async () => {
      window.history.replaceState(null, '', '/admin/domains/example.net')
      const auth = fakeAuth()
      const api = adminApi('SUPER_ADMIN', {
        '/api/admin/domains/example.net': { data: { domain: DOMAINS.data[0], dns: null }, meta: { dnsPending: true } },
        'PATCH /api/admin/domains/example.net': new ApiError(401, 'unauthorized', 'Sign in again.'),
      })
      const { container } = render(<App boot={vi.fn().mockResolvedValue({ auth, api })} />)

      await userEvent.click(await screen.findByRole('button', { name: 'Suspend' }))
      const dialog = await screen.findByRole('alertdialog')
      // The open dialog hides the rest of the page; the sign-in page must not stay hidden.
      await waitFor(() => expect(container).toHaveAttribute('aria-hidden', 'true'))
      await userEvent.click(within(dialog).getByRole('button', { name: 'Suspend' }))

      expect(await screen.findByRole('button', { name: 'Sign in' })).toBeInTheDocument()
      expect(auth.signOut).toHaveBeenCalledOnce()
    })
  })
})
