import { FluentProvider, webLightTheme } from '@fluentui/react-components'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { describe, expect, it, vi } from 'vitest'
import type { AuthService } from '../auth/types'
import { fakeAuth } from '../test/fakes'
import { SecurityPanel } from './SecurityPanel'

function Harness({ auth }: { auth: AuthService }) {
  const [open, setOpen] = useState(true)
  return (
    <>
      <button type="button" onClick={() => setOpen(true)}>
        Open security
      </button>
      <SecurityPanel auth={auth} email="hello@example.net" open={open} onClose={() => setOpen(false)} />
    </>
  )
}

function renderPanel(auth: AuthService) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <FluentProvider theme={webLightTheme}>
      <QueryClientProvider client={queryClient}>
        <Harness auth={auth} />
      </QueryClientProvider>
    </FluentProvider>,
  )
}

async function enterCode(code: string) {
  await userEvent.type(await screen.findByLabelText('Code from your authenticator app'), code)
  await userEvent.click(screen.getByRole('button', { name: 'Turn on' }))
}

describe('SecurityPanel', () => {
  it('turns on two-step verification with a code from the app', async () => {
    const isTotpEnabled = vi.fn().mockResolvedValueOnce(false).mockResolvedValue(true)
    const auth = fakeAuth({ isTotpEnabled })
    renderPanel(auth)

    expect(await screen.findByText('Two-step verification is off.')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Set up' }))
    await enterCode('123456')

    expect(auth.startTotpSetup).toHaveBeenCalledWith('hello@example.net')
    expect(auth.verifyTotpSetup).toHaveBeenCalledWith('123456')
    expect(auth.preferTotp).toHaveBeenCalledOnce()
    expect(await screen.findByRole('status')).toHaveTextContent('Two-step verification is on.')
  })

  it('explains a wrong code and lets the user try again', async () => {
    const wrong = Object.assign(new Error('Code mismatch'), { name: 'EnableSoftwareTokenMFAException' })
    const auth = fakeAuth({ verifyTotpSetup: vi.fn().mockRejectedValueOnce(wrong).mockResolvedValue(undefined) })
    renderPanel(auth)

    await userEvent.click(await screen.findByRole('button', { name: 'Set up' }))
    await enterCode('000000')

    expect(await screen.findByText('That code is not correct. Try the newest code from your app.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Turn on' })).toBeEnabled()
  })

  it('finishes without a new code when only the last step failed', async () => {
    const isTotpEnabled = vi.fn().mockResolvedValueOnce(false).mockResolvedValue(true)
    const preferTotp = vi.fn().mockRejectedValueOnce(new Error('network')).mockResolvedValue(undefined)
    const auth = fakeAuth({ isTotpEnabled, preferTotp })
    renderPanel(auth)

    await userEvent.click(await screen.findByRole('button', { name: 'Set up' }))
    await enterCode('123456')
    await userEvent.click(await screen.findByRole('button', { name: 'Finish turning on' }))

    expect(auth.verifyTotpSetup).toHaveBeenCalledOnce()
    expect(preferTotp).toHaveBeenCalledTimes(2)
    expect(await screen.findByRole('status')).toHaveTextContent('Two-step verification is on.')
  })

  it('does not claim success unless Cognito reports TOTP as on', async () => {
    const auth = fakeAuth({ isTotpEnabled: vi.fn().mockResolvedValue(false) })
    renderPanel(auth)

    await userEvent.click(await screen.findByRole('button', { name: 'Set up' }))
    await enterCode('123456')

    expect(await screen.findByText('Two-step verification did not turn on. Try again.')).toBeInTheDocument()
    expect(screen.queryByText('Two-step verification is on.')).toBeNull()
  })

  it('starts over, without the old key, after the panel is closed mid-setup', async () => {
    renderPanel(fakeAuth())

    await userEvent.click(await screen.findByRole('button', { name: 'Set up' }))
    expect(await screen.findByText('ABCD EFGH IJKL MNOP')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Close' }))
    // The page behind the panel stays aria-hidden until Fluent's focus manager
    // catches up with the close, so wait for the button rather than assume it.
    await userEvent.click(await screen.findByRole('button', { name: 'Open security' }))

    expect(await screen.findByRole('button', { name: 'Set up' })).toBeInTheDocument()
    expect(screen.queryByText('ABCD EFGH IJKL MNOP')).toBeNull()
  })

  it('tells an expired session to sign in again, not that the password is wrong', async () => {
    const expired = Object.assign(new Error('Access Token has expired'), { name: 'NotAuthorizedException' })
    renderPanel(fakeAuth({ startTotpSetup: vi.fn().mockRejectedValue(expired) }))

    await userEvent.click(await screen.findByRole('button', { name: 'Set up' }))

    expect(await screen.findByText('Your session has expired. Sign out and sign in again.')).toBeInTheDocument()
  })

  it('says when it is already on', async () => {
    renderPanel(fakeAuth({ isTotpEnabled: vi.fn().mockResolvedValue(true) }))

    expect(await screen.findByText('Two-step verification is on.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Set up' })).toBeNull()
  })

  it('offers a retry when the state cannot be read', async () => {
    const isTotpEnabled = vi.fn().mockRejectedValueOnce(new Error('offline')).mockResolvedValue(true)
    renderPanel(fakeAuth({ isTotpEnabled }))

    await userEvent.click(await screen.findByRole('button', { name: 'Retry' }))

    expect(await screen.findByText('Two-step verification is on.')).toBeInTheDocument()
  })
})
