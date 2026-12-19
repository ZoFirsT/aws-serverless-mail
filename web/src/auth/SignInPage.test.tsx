import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/client'
import { I18nProvider } from '../i18n/I18n'
import { LANGUAGE_KEY } from '../i18n/useI18n'
import { fakeAuth, fakeRecovery } from '../test/fakes'
import type { PasswordRecovery } from './recovery'
import { SignInPage } from './SignInPage'

async function signIn(email = 'hello@example.net', password = 'Correct-Horse-1') {
  await userEvent.type(screen.getByLabelText('Email'), email)
  await userEvent.type(screen.getByLabelText('Password'), password)
  await userEvent.click(screen.getByRole('button', { name: 'Sign in' }))
}

afterEach(() => window.localStorage.removeItem(LANGUAGE_KEY))

describe('SignInPage', () => {
  it('signs in with email and password', async () => {
    const auth = fakeAuth()
    const onSignedIn = vi.fn()
    render(<SignInPage auth={auth} onSignedIn={onSignedIn} />)

    await signIn()

    expect(auth.signIn).toHaveBeenCalledWith('hello@example.net', 'Correct-Horse-1')
    expect(onSignedIn).toHaveBeenCalledOnce()
  })

  describe('with a forgotten password', () => {
    async function askForCode(recovery: PasswordRecovery, auth = fakeAuth()) {
      const onSignedIn = vi.fn()
      render(<SignInPage auth={auth} recovery={recovery} onSignedIn={onSignedIn} />)
      await userEvent.type(screen.getByLabelText('Email'), ' Alice@example.net')
      await userEvent.click(screen.getByRole('button', { name: 'Forgot your password?' }))
      await userEvent.click(await screen.findByRole('button', { name: 'Send a code' }))
      return onSignedIn
    }

    it('takes a code from the recovery address, then asks for a new password', async () => {
      const auth = fakeAuth({ signIn: vi.fn().mockResolvedValue({ kind: 'newPassword' }) })
      const recovery = fakeRecovery()
      const onSignedIn = await askForCode(recovery, auth)

      expect(recovery.requestCode).toHaveBeenCalledWith('alice@example.net')
      // It does not say that the address has an account.
      expect(await screen.findByText(/If alice@example\.net has a recovery address/)).toBeInTheDocument()
      await userEvent.type(screen.getByLabelText('Code from the email'), '01ab-cd23-wxyz')
      await userEvent.click(screen.getByRole('button', { name: 'Continue' }))

      expect(recovery.redeem).toHaveBeenCalledWith('alice@example.net', '01ABCD23WXYZ')
      expect(auth.signIn).toHaveBeenCalledWith('alice@example.net', 'Temp-1')
      await userEvent.type(await screen.findByLabelText('New password'), 'A-much-better-pw-1')
      await userEvent.type(screen.getByLabelText('Confirm new password'), 'A-much-better-pw-1')
      await userEvent.click(screen.getByRole('button', { name: 'Set password' }))
      expect(auth.confirmNewPassword).toHaveBeenCalledWith('A-much-better-pw-1')
      expect(onSignedIn).toHaveBeenCalledOnce()
    })

    it('says whom to ask without a recovery address, and goes back', async () => {
      render(<SignInPage auth={fakeAuth()} recovery={fakeRecovery()} onSignedIn={vi.fn()} />)
      await userEvent.click(screen.getByRole('button', { name: 'Forgot your password?' }))

      expect(await screen.findByText(/Ask the person who manages your mail domain/)).toBeInTheDocument()
      expect(screen.getByLabelText('Email')).toHaveFocus()
      await userEvent.click(screen.getByRole('button', { name: 'Back to sign in' }))
      expect(await screen.findByLabelText('Password')).toBeInTheDocument()
    })

    it('says a wrong code in plain words, keeps the form, and can send a new one', async () => {
      const recovery = fakeRecovery({ redeem: vi.fn().mockRejectedValue(new ApiError(400, 'wrong_code', 'the code is wrong')) })
      const auth = fakeAuth()
      await askForCode(recovery, auth)

      const code = await screen.findByLabelText('Code from the email')
      expect(screen.getByRole('button', { name: 'Continue' })).toBeDisabled()
      await userEvent.type(code, '01AB')
      expect(screen.getByText('The code is 12 letters and digits.')).toBeInTheDocument()
      await userEvent.type(code, 'CD23WXYZ{Enter}')

      expect(await screen.findByText('The code is wrong, used up or expired. Send a new one.')).toBeInTheDocument()
      expect(auth.signIn).not.toHaveBeenCalled()
      await userEvent.click(screen.getByRole('button', { name: 'Send a new code' }))
      expect(recovery.requestCode).toHaveBeenCalledTimes(2)
      expect(await screen.findByText('Asked for a new code.')).toBeInTheDocument()
      expect(screen.queryByText('The code is wrong, used up or expired. Send a new one.')).not.toBeInTheDocument()
      expect(screen.getByLabelText('Code from the email')).toHaveValue('')
    })

    it('stays where it is when the mail service cannot be reached', async () => {
      await askForCode(fakeRecovery({ requestCode: vi.fn().mockRejectedValue(new ApiError(429, 'unavailable', 'slow down')) }))

      expect(await screen.findByText('The mail service is not available. Try again later.')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Send a code' })).toBeEnabled()
    })
  })

  it('shows every step in Thai when the browser asks for it', async () => {
    const auth = fakeAuth({ signIn: vi.fn().mockResolvedValue({ kind: 'newPassword' }) })
    window.localStorage.setItem(LANGUAGE_KEY, 'th')
    render(
      <I18nProvider>
        <SignInPage auth={auth} onSignedIn={vi.fn()} />
      </I18nProvider>,
    )
    await userEvent.type(screen.getByLabelText('อีเมล'), 'hello@example.net')
    await userEvent.type(screen.getByLabelText('รหัสผ่าน'), 'Correct-Horse-1')
    await userEvent.click(screen.getByRole('button', { name: 'เข้าสู่ระบบ' }))

    expect(await screen.findByText(/อย่างน้อย 12 ตัว/)).toBeInTheDocument()
    expect(screen.queryByText(/At least 12 characters/)).not.toBeInTheDocument()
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
