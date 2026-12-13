import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import App from './App'
import { ApiError } from './api/client'
import { fakeApi, fakeAuth } from './test/fakes'

describe('App', () => {
  it('explains when the app cannot start', async () => {
    render(<App boot={vi.fn().mockRejectedValue(new Error('Could not load /config.json: HTTP 404'))} />)

    expect(await screen.findByRole('alert')).toHaveTextContent('Could not load /config.json: HTTP 404')
  })

  it('asks a signed-out visitor to sign in', async () => {
    const auth = fakeAuth({ isSignedIn: vi.fn().mockResolvedValue(false) })
    render(<App boot={vi.fn().mockResolvedValue({ auth, api: fakeApi({}) })} />)

    expect(await screen.findByRole('button', { name: 'Sign in' })).toBeInTheDocument()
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

  it('nudges an admin without two-step verification to set it up', async () => {
    const auth = fakeAuth({ isTotpEnabled: vi.fn().mockResolvedValue(false) })
    const api = fakeApi({
      '/api/me': { data: { userId: 'u1', email: 'hello@example.net', domain: 'example.net', role: 'SUPER_ADMIN' }, meta: {} },
      '/api/folders': { data: [], meta: {} },
      '/api/folders/inbox/messages?limit=50': { data: [], meta: {} },
    })
    render(<App boot={vi.fn().mockResolvedValue({ auth, api })} />)

    await userEvent.click(await screen.findByRole('button', { name: 'Set up two-step verification' }))

    expect(await screen.findByRole('dialog', { name: 'Security' })).toBeInTheDocument()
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
    // Users who are not admins are not nagged, even once the MFA state is known.
    expect(await screen.findByText('Two-step verification is off.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Set up two-step verification' })).toBeNull()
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
})
