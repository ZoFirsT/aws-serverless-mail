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
      await userEvent.type(screen.getByLabelText('Email'), 'alice@example.net')
      await userEvent.click(screen.getByRole('button', { name: 'Back to sign in' }))
      expect(await screen.findByLabelText('Password')).toBeInTheDocument()
      expect(screen.getByLabelText('Email')).toHaveValue('alice@example.net')
      expect(screen.getByLabelText('Email')).toHaveFocus()
    })

    it('only says whom to ask where the platform has no recovery', async () => {
      render(<SignInPage auth={fakeAuth()} onSignedIn={vi.fn()} />)
      await userEvent.click(screen.getByRole('button', { name: 'Forgot your password?' }))

      expect(await screen.findByText(/Ask the person who manages your mail domain/)).toBeInTheDocument()
      expect(screen.queryByText(/recovery address/)).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'Send a code' })).not.toBeInTheDocument()
      await userEvent.click(screen.getByRole('button', { name: 'Back to sign in' }))
      expect(await screen.findByLabelText('Password')).toBeInTheDocument()
    })

    async function useCode() {
      await userEvent.type(await screen.findByLabelText('Code from the email'), '01ab-cd23-wxyz')
      await userEvent.click(screen.getByRole('button', { name: 'Continue' }))
    }

    it('signs in again with the same temporary password when only the sign-in failed', async () => {
      const signIn = vi
        .fn()
        .mockRejectedValueOnce(Object.assign(new Error('offline'), { name: 'NetworkError' }))
        .mockResolvedValue({ kind: 'newPassword' })
      const recovery = fakeRecovery()
      await askForCode(recovery, fakeAuth({ signIn }))
      await useCode()

      expect(await screen.findByRole('alert')).not.toBeEmptyDOMElement()
      await userEvent.click(screen.getByRole('button', { name: 'Continue' }))

      expect(await screen.findByLabelText('New password')).toHaveFocus()
      // The code works only once.
      expect(recovery.redeem).toHaveBeenCalledOnce()
      expect(signIn).toHaveBeenLastCalledWith('alice@example.net', 'Temp-1')
    })

    it('asks for a new code when the temporary password is refused', async () => {
      const refused = Object.assign(new Error('Incorrect username or password.'), { name: 'NotAuthorizedException' })
      const recovery = fakeRecovery()
      await askForCode(recovery, fakeAuth({ signIn: vi.fn().mockRejectedValue(refused) }))
      await useCode()

      expect(await screen.findByText('The password could not be reset. Send a new code and try again.')).toBeInTheDocument()
      await userEvent.click(screen.getByRole('button', { name: 'Continue' }))
      expect(recovery.redeem).toHaveBeenCalledTimes(2)
    })

    it('starts over with a new code when the user took too long to choose a password', async () => {
      const expired = Object.assign(new Error('session is expired'), { name: 'NotAuthorizedException' })
      const auth = fakeAuth({
        signIn: vi.fn().mockResolvedValue({ kind: 'newPassword' }),
        confirmNewPassword: vi.fn().mockRejectedValue(expired),
      })
      await askForCode(fakeRecovery(), auth)
      await useCode()
      await userEvent.type(await screen.findByLabelText('New password'), 'A-much-better-pw-1')
      await userEvent.type(screen.getByLabelText('Confirm new password'), 'A-much-better-pw-1')
      await userEvent.click(screen.getByRole('button', { name: 'Set password' }))

      // Nobody knows the temporary password, so signing in again is no way out.
      expect(await screen.findByText('That took too long. Ask for a new code.')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Send a code' })).toBeInTheDocument()
      expect(screen.getByLabelText('Email')).toHaveValue('alice@example.net')
    })

    it('cannot go back while a request is on its way', async () => {
      let answer = () => {}
      const recovery = fakeRecovery({ requestCode: vi.fn().mockReturnValue(new Promise<void>((resolve) => (answer = resolve))) })
      await askForCode(recovery)

      expect(screen.getByRole('button', { name: 'Back to sign in' })).toBeDisabled()
      answer()
      expect(await screen.findByLabelText('Code from the email')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Back to sign in' })).toBeEnabled()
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

    it('stays where it is when too many people ask', async () => {
      await askForCode(fakeRecovery({ requestCode: vi.fn().mockRejectedValue(new ApiError(429, 'throttled', 'slow down')) }))

      expect(await screen.findByText('Too many requests right now. Wait a minute, then try again.')).toBeInTheDocument()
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
