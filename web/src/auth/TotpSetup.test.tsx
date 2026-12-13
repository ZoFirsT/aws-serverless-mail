import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import * as totp from './totp'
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

    await userEvent.type(screen.getByLabelText('Code from your authenticator app'), ' 123 456 ')
    await userEvent.click(screen.getByRole('button', { name: 'Turn on' }))

    expect(onVerify).toHaveBeenCalledWith('123456')
  })

  it('never shows the QR code of an earlier secret', async () => {
    const { rerender } = render(<TotpSetup setup={SETUP} busy={false} onVerify={vi.fn()} />)
    const first = (await screen.findByRole('img')).getAttribute('src')

    rerender(<TotpSetup setup={{ secret: 'QRSTUVWXYZ234567', uri: 'otpauth://totp/y?secret=QRSTUVWXYZ234567' }} busy={false} onVerify={vi.fn()} />)

    await vi.waitFor(() => expect(screen.getByRole('img').getAttribute('src')).not.toBe(first))
    expect(screen.getByText('QRST UVWX YZ23 4567')).toBeInTheDocument()
  })

  it('falls back to the key when the QR code cannot be drawn', async () => {
    vi.spyOn(totp, 'qrDataUrl').mockRejectedValueOnce(new Error('too long'))
    render(<TotpSetup setup={SETUP} busy={false} onVerify={vi.fn()} />)

    expect(await screen.findByText('The QR code could not be drawn. Enter the key below instead.')).toBeInTheDocument()
  })
})
