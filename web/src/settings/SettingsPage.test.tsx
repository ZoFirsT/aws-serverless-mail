import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import App from '../App'
import { ApiError } from '../api/client'
import { navigateTo } from '../navigation'
import { fakeApi, fakeAuth, fakeScreen } from '../test/fakes'

const api = () =>
  fakeApi({
    '/api/me': { data: { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'USER' }, meta: {} },
    '/api/folders': { data: [], meta: {} },
    '/api/folders/inbox/messages?limit=50': { data: [], meta: {} },
    '/api/identities': { data: [{ address: 'hello@example.net', kind: 'mailbox', name: 'Alice' }], meta: {} },
    '/api/settings/signature': { data: { text: '' }, meta: {} },
    '/api/settings/vacation': { data: { enabled: false, subject: '', text: '' }, meta: {} },
    '/api/settings/forwarding': { data: { verified: false, pending: false }, meta: {} },
  })

/** Opens the app at a path, as if the reader had come from their Inbox. */
function open(path: string, routes = api()) {
  const auth = fakeAuth()
  window.history.replaceState(null, '', '/mail/inbox')
  render(<App boot={vi.fn().mockResolvedValue({ auth, api: routes })} />)
  act(() => navigateTo(path))
  return { auth, api: routes }
}

async function typeName(path: string) {
  const app = open(path)
  const box = await screen.findByRole('textbox', { name: 'Your name' })
  await waitFor(() => expect(box).toHaveValue('Alice'))
  await userEvent.type(box, ' B')
  return { ...app, box }
}

const question = () => screen.findByRole('alertdialog', { name: 'Leave without saving?' })
const answer = async (name: 'Cancel' | 'Leave') => userEvent.click(within(await question()).getByRole('button', { name }))
const sections = () => screen.findByRole('navigation', { name: 'Settings' })

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
  window.history.replaceState(null, '', '/')
})

describe('leaving the settings with a change not saved', () => {
  it('asks when the reader presses Back, and keeps the change if they stay', async () => {
    const { box } = await typeName('/settings/identity')

    window.history.back()
    await answer('Cancel')
    await waitFor(() => expect(window.location.pathname).toBe('/settings/identity'))
    expect(box).toHaveValue('Alice B')

    window.history.back()
    await answer('Leave')
    await waitFor(() => expect(window.location.pathname).toBe('/mail/inbox'))
    expect(screen.queryByRole('textbox', { name: 'Your name' })).not.toBeInTheDocument()
  })

  it('does not ask for a link to the section already shown, and goes on guarding', async () => {
    const { box } = await typeName('/settings/identity')

    await userEvent.click(within(await sections()).getByRole('link', { name: 'Name and signature' }))
    await userEvent.click(screen.getByRole('link', { name: 'Settings' }))
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(box).toHaveValue('Alice B')

    await userEvent.click(within(await sections()).getByRole('link', { name: 'Automatic reply' }))
    expect(await question()).toBeInTheDocument()
  })

  it('keeps the change when the window narrows, as when a tablet is turned', async () => {
    const resize = fakeScreen({ narrow: false })
    const { box } = await typeName('/settings')
    expect(window.location.pathname).toBe('/settings/identity')

    act(() => resize({ narrow: true }))

    expect(box).toBeInTheDocument()
    expect(box).toHaveValue('Alice B')
  })

  it('keeps the change when reading the account again fails', async () => {
    const routes = api()
    const answered = routes.get.getMockImplementation() as (path: string) => Promise<unknown>
    open('/settings/identity', routes)
    const box = await screen.findByRole('textbox', { name: 'Your name' })
    await waitFor(() => expect(box).toHaveValue('Alice'))
    await userEvent.type(box, ' B')
    const failed: string[] = []
    routes.get.mockImplementation(async (path: string) => {
      if (path === '/api/me') {
        failed.push(path)
        throw new ApiError(403, 'forbidden', 'down')
      }
      return answered(path)
    })

    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(Date.now() + 120_000)
    act(() => {
      window.dispatchEvent(new Event('visibilitychange'))
    })
    await waitFor(() => expect(failed.length).toBeGreaterThan(0))
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))

    expect(screen.getByRole('textbox', { name: 'Your name' })).toHaveValue('Alice B')
  })

  it('asks before signing out', async () => {
    const { auth, box } = await typeName('/settings/identity')
    const signOut = async () => {
      // The page stays hidden from queries until the last dialog has closed.
      await userEvent.click(await screen.findByRole('button', { name: /hello@example\.net/ }))
      await userEvent.click(await screen.findByRole('menuitem', { name: /sign out/i }))
    }

    await signOut()
    await answer('Cancel')
    await waitFor(() => expect(screen.queryByRole('alertdialog', { hidden: true })).not.toBeInTheDocument())
    expect(auth.signOut).not.toHaveBeenCalled()
    expect(box).toHaveValue('Alice B')

    await signOut()
    await answer('Leave')
    await waitFor(() => expect(auth.signOut).toHaveBeenCalled())
  })

  it('counts an address typed for forwarding, though it was not sent yet', async () => {
    open('/settings/forwarding')
    await userEvent.type(await screen.findByRole('textbox'), 'me@elsewhere.org')

    await userEvent.click(within(await sections()).getByRole('link', { name: 'Automatic reply' }))

    expect(await question()).toBeInTheDocument()
  })

  it.each(['Discard changes', 'Save'])('leaves the keyboard on the card after %s', async (action) => {
    const routes = api()
    routes.send.mockResolvedValue({ data: { name: 'Alice B' }, meta: {} })
    open('/settings/identity', routes)
    const box = await screen.findByRole('textbox', { name: 'Your name' })
    await waitFor(() => expect(box).toHaveValue('Alice'))
    await userEvent.type(box, ' B')
    const card = box.closest('form')!

    await userEvent.click(within(card).getByRole('button', { name: action }))

    await waitFor(() => expect(card).toContainElement(document.activeElement as HTMLElement))
  })
})
