import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { fakeAuth } from '../test/fakes'
import { SignInPage } from './SignInPage'

async function signIn(email = 'hello@example.net', password = 'Correct-Horse-1') {
  await userEvent.type(screen.getByLabelText('Email'), email)
  await userEvent.type(screen.getByLabelText('Password'), password)
  await userEvent.click(screen.getByRole('button', { name: 'Sign in' }))
}

describe('SignInPage', () => {
  it('signs in with email and password', async () => {
    const auth = fakeAuth()
    const onSignedIn = vi.fn()
    render(<SignInPage auth={auth} onSignedIn={onSignedIn} />)

    await signIn()

    expect(auth.signIn).toHaveBeenCalledWith('hello@example.net', 'Correct-Horse-1')
    expect(onSignedIn).toHaveBeenCalledOnce()
  })

  it('asks invited users to choose their own password, twice', async () => {
    const auth = fakeAuth({ signIn: vi.fn().mockResolvedValue({ kind: 'newPassword' }) })
    const onSignedIn = vi.fn()
    render(<SignInPage auth={auth} onSignedIn={onSignedIn} />)
    await signIn()

    // The hint matches the pool's policy (infra/lib/auth-stack.ts): no symbol is required.
    expect(await screen.findByText('At least 12 characters, with upper and lower case letters and a number.')).toBeInTheDocument()
    await userEvent.type(await screen.findByLabelText('New password'), 'A-much-better-pw-1')
    await userEvent.type(screen.getByLabelText('Confirm new password'), 'A-different-pw-1')
    await userEvent.click(screen.getByRole('button', { name: 'Set password' }))

    expect(screen.getByRole('alert')).toHaveTextContent('The passwords do not match.')
    expect(auth.confirmNewPassword).not.toHaveBeenCalled()

    await userEvent.clear(screen.getByLabelText('Confirm new password'))
    await userEvent.type(screen.getByLabelText('Confirm new password'), 'A-much-better-pw-1')
    await userEvent.click(screen.getByRole('button', { name: 'Set password' }))

    expect(auth.confirmNewPassword).toHaveBeenCalledWith('A-much-better-pw-1')
    expect(onSignedIn).toHaveBeenCalledOnce()
  })

  it('asks for the code from the authenticator app when MFA is on', async () => {
    const auth = fakeAuth({ signIn: vi.fn().mockResolvedValue({ kind: 'totp' }) })
    render(<SignInPage auth={auth} onSignedIn={vi.fn()} />)
    await signIn()

    await userEvent.type(await screen.findByLabelText('Code from your authenticator app'), '123456')
    await userEvent.click(screen.getByRole('button', { name: 'Verify' }))

    expect(auth.confirmTotp).toHaveBeenCalledWith('123456')
  })

  it('walks a user who must set up TOTP through adding the account to an app', async () => {
    const setup = { secret: 'ABCDEFGHIJKLMNOP', uri: 'otpauth://totp/x?secret=ABCDEFGHIJKLMNOP' }
    const auth = fakeAuth({ signIn: vi.fn().mockResolvedValue({ kind: 'totpSetup', setup }) })
    const onSignedIn = vi.fn()
    render(<SignInPage auth={auth} onSignedIn={onSignedIn} />)
    await signIn()

    expect(await screen.findByText('ABCD EFGH IJKL MNOP')).toBeInTheDocument()
    await userEvent.type(screen.getByLabelText('Code from your authenticator app'), '123456')
    await userEvent.click(screen.getByRole('button', { name: 'Turn on' }))

    expect(auth.confirmTotp).toHaveBeenCalledWith('123456')
    expect(onSignedIn).toHaveBeenCalledOnce()
  })

  it('goes back to the start when a later step finds the sign-in has expired', async () => {
    const expired = Object.assign(new Error('Invalid session for the user, session is expired.'), { name: 'NotAuthorizedException' })
    const auth = fakeAuth({
      signIn: vi.fn().mockResolvedValue({ kind: 'totp' }),
      confirmTotp: vi.fn().mockRejectedValue(expired),
    })
    render(<SignInPage auth={auth} onSignedIn={vi.fn()} />)
    await signIn()

    await userEvent.type(await screen.findByLabelText('Code from your authenticator app'), '123456')
    await userEvent.click(screen.getByRole('button', { name: 'Verify' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('The sign-in took too long. Sign in again.')
    expect(screen.getByLabelText('Email')).toBeInTheDocument()
  })

  it('shows why sign-in failed and lets the user try again', async () => {
    const error = Object.assign(new Error('Incorrect username or password.'), { name: 'NotAuthorizedException' })
    const auth = fakeAuth({ signIn: vi.fn().mockRejectedValueOnce(error).mockResolvedValue({ kind: 'done' }) })
    const onSignedIn = vi.fn()
    render(<SignInPage auth={auth} onSignedIn={onSignedIn} />)

    await signIn()

    expect(await screen.findByRole('alert')).toHaveTextContent('Incorrect email or password.')
    await userEvent.click(screen.getByRole('button', { name: 'Sign in' }))
    await waitFor(() => expect(onSignedIn).toHaveBeenCalledOnce())
  })

  it('says so when Cognito asks for a step the app does not support yet', async () => {
    const auth = fakeAuth({ signIn: vi.fn().mockResolvedValue({ kind: 'unsupported', detail: 'CONTINUE_SIGN_IN_WITH_MFA_SELECTION' }) })
    render(<SignInPage auth={auth} onSignedIn={vi.fn()} />)

    await signIn()

    expect(await screen.findByRole('alert')).toHaveTextContent(/not supported yet/)
  })
})
