import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { TotpSetup } from './TotpSetup'

const SETUP = { secret: 'ABCDEFGHIJKLMNOP', uri: 'otpauth://totp/Serverless%20Mail:a%40example.net?secret=ABCDEFGHIJKLMNOP' }

describe('TotpSetup', () => {
  it('shows a QR code and the secret for typing by hand', async () => {
    render(<TotpSetup setup={SETUP} busy={false} onVerify={vi.fn()} />)

    const qr = await screen.findByRole('img', { name: 'QR code for your authenticator app' })
    expect(qr.getAttribute('src')).toMatch(/^data:image\/svg\+xml,/)
    expect(screen.getByText('ABCD EFGH IJKL MNOP')).toBeInTheDocument()
  })

  it('sends the six-digit code from the app', async () => {
    const onVerify = vi.fn()
    render(<TotpSetup setup={SETUP} busy={false} onVerify={onVerify} />)

    await userEvent.type(screen.getByLabelText('Code from your authenticator app'), ' 123456 ')
    await userEvent.click(screen.getByRole('button', { name: 'Turn on' }))

    expect(onVerify).toHaveBeenCalledWith('123456')
  })
})
