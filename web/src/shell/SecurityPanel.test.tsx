import { FluentProvider, webLightTheme } from '@fluentui/react-components'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import type { AuthService } from '../auth/types'
import { fakeAuth } from '../test/fakes'
import { SecurityPanel } from './SecurityPanel'

function renderPanel(auth: AuthService) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <FluentProvider theme={webLightTheme}>
      <QueryClientProvider client={queryClient}>
        <SecurityPanel auth={auth} email="hello@example.net" open onClose={vi.fn()} />
      </QueryClientProvider>
    </FluentProvider>,
  )
}

describe('SecurityPanel', () => {
  it('turns on two-step verification with a code from the app', async () => {
    const isTotpEnabled = vi.fn().mockResolvedValueOnce(false).mockResolvedValue(true)
    const auth = fakeAuth({ isTotpEnabled })
    renderPanel(auth)

    expect(await screen.findByText('Two-step verification is off.')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Set up' }))
    await userEvent.type(await screen.findByLabelText('Code from your authenticator app'), '123456')
    await userEvent.click(screen.getByRole('button', { name: 'Turn on' }))

    expect(auth.startTotpSetup).toHaveBeenCalledWith('hello@example.net')
    expect(auth.finishTotpSetup).toHaveBeenCalledWith('123456')
    expect(await screen.findByText('Two-step verification is on.')).toBeInTheDocument()
  })

  it('explains a wrong code and lets the user try again', async () => {
    const wrong = Object.assign(new Error('Code mismatch'), { name: 'EnableSoftwareTokenMFAException' })
    const auth = fakeAuth({ finishTotpSetup: vi.fn().mockRejectedValueOnce(wrong).mockResolvedValue(undefined) })
    renderPanel(auth)

    await userEvent.click(await screen.findByRole('button', { name: 'Set up' }))
    await userEvent.type(await screen.findByLabelText('Code from your authenticator app'), '000000')
    await userEvent.click(screen.getByRole('button', { name: 'Turn on' }))

    expect(await screen.findByText('That code is not correct. Try the newest code from your app.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Turn on' })).toBeEnabled()
  })

  it('says when it is already on', async () => {
    renderPanel(fakeAuth({ isTotpEnabled: vi.fn().mockResolvedValue(true) }))

    expect(await screen.findByText('Two-step verification is on.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Set up' })).toBeNull()
  })
})
