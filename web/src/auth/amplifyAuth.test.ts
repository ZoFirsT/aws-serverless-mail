import { beforeEach, describe, expect, it, vi } from 'vitest'

const amplify = vi.hoisted(() => ({
  configure: vi.fn(),
  signIn: vi.fn(),
  confirmSignIn: vi.fn(),
  signOut: vi.fn(),
  getCurrentUser: vi.fn(),
  fetchAuthSession: vi.fn(),
  fetchMFAPreference: vi.fn(),
  setUpTOTP: vi.fn(),
  verifyTOTPSetup: vi.fn(),
  updateMFAPreference: vi.fn(),
}))
vi.mock('aws-amplify', () => ({ Amplify: { configure: amplify.configure } }))
vi.mock('aws-amplify/auth', () => amplify)

const { createAmplifyAuth } = await import('./amplifyAuth')

const CONFIG = { region: 'ap-southeast-1', userPoolId: 'ap-southeast-1_abc', userPoolClientId: 'client1' }

describe('createAmplifyAuth', () => {
  beforeEach(() => vi.clearAllMocks())

  it('configures Amplify for this pool and client only', () => {
    createAmplifyAuth(CONFIG)

    expect(amplify.configure).toHaveBeenCalledWith({
      Auth: { Cognito: { userPoolId: 'ap-southeast-1_abc', userPoolClientId: 'client1', loginWith: { email: true } } },
    })
  })

  it.each([
    ['DONE', { kind: 'done' }],
    ['CONFIRM_SIGN_IN_WITH_NEW_PASSWORD_REQUIRED', { kind: 'newPassword' }],
    ['CONFIRM_SIGN_IN_WITH_TOTP_CODE', { kind: 'totp' }],
    ['CONTINUE_SIGN_IN_WITH_MFA_SELECTION', { kind: 'unsupported', detail: 'CONTINUE_SIGN_IN_WITH_MFA_SELECTION' }],
  ])('maps the %s step', async (signInStep, step) => {
    amplify.signIn.mockResolvedValue({ nextStep: { signInStep } })

    await expect(createAmplifyAuth(CONFIG).signIn('a@example.net', 'pw')).resolves.toEqual(step)
  })

  it('signs in with SRP, by email, and sends the answers of later steps', async () => {
    amplify.signIn.mockResolvedValue({ nextStep: { signInStep: 'DONE' } })
    amplify.confirmSignIn.mockResolvedValue({ nextStep: { signInStep: 'DONE' } })
    const auth = createAmplifyAuth(CONFIG)

    await auth.signIn(' A@Example.net ', 'pw')
    await auth.confirmNewPassword('new-pw')
    await auth.confirmTotp('123456')

    expect(amplify.signIn).toHaveBeenCalledWith({
      username: 'a@example.net',
      password: 'pw',
      options: { authFlowType: 'USER_SRP_AUTH' },
    })
    expect(amplify.confirmSignIn).toHaveBeenNthCalledWith(1, { challengeResponse: 'new-pw' })
    expect(amplify.confirmSignIn).toHaveBeenNthCalledWith(2, { challengeResponse: '123456' })
  })

  it('clears a leftover session and tries once more when Amplify says a user is already signed in', async () => {
    const leftover = Object.assign(new Error('There is already a signed in user.'), { name: 'UserAlreadyAuthenticatedException' })
    amplify.signIn.mockRejectedValueOnce(leftover).mockResolvedValueOnce({ nextStep: { signInStep: 'DONE' } })

    await expect(createAmplifyAuth(CONFIG).signIn('a@example.net', 'pw')).resolves.toEqual({ kind: 'done' })
    expect(amplify.signOut).toHaveBeenCalledOnce()
    expect(amplify.signIn).toHaveBeenCalledTimes(2)
  })

  it('asks a user who must set up TOTP to add this account to an authenticator app', async () => {
    const getSetupUri = vi.fn().mockReturnValue(new URL('otpauth://totp/Serverless%20Mail:a%40example.net?secret=ABC'))
    amplify.signIn.mockResolvedValue({
      nextStep: { signInStep: 'CONTINUE_SIGN_IN_WITH_TOTP_SETUP', totpSetupDetails: { sharedSecret: 'ABC', getSetupUri } },
    })

    const step = await createAmplifyAuth(CONFIG).signIn('A@example.net', 'pw')

    expect(step).toEqual({
      kind: 'totpSetup',
      setup: { secret: 'ABC', uri: 'otpauth://totp/Serverless%20Mail:a%40example.net?secret=ABC' },
    })
    expect(getSetupUri).toHaveBeenCalledWith('Serverless Mail', 'a@example.net')
  })

  it('reports whether TOTP is on', async () => {
    amplify.fetchMFAPreference.mockResolvedValueOnce({ enabled: ['TOTP'], preferred: 'TOTP' }).mockResolvedValueOnce({})
    const auth = createAmplifyAuth(CONFIG)

    await expect(auth.isTotpEnabled()).resolves.toBe(true)
    await expect(auth.isTotpEnabled()).resolves.toBe(false)
  })

  it('sets up TOTP for a signed-in user and makes it the preferred method', async () => {
    const getSetupUri = vi.fn().mockReturnValue(new URL('otpauth://totp/x?secret=XYZ'))
    amplify.setUpTOTP.mockResolvedValue({ sharedSecret: 'XYZ', getSetupUri })
    const auth = createAmplifyAuth(CONFIG)

    await expect(auth.startTotpSetup('a@example.net')).resolves.toEqual({ secret: 'XYZ', uri: 'otpauth://totp/x?secret=XYZ' })
    await auth.finishTotpSetup('654321')

    expect(getSetupUri).toHaveBeenCalledWith('Serverless Mail', 'a@example.net')
    expect(amplify.verifyTOTPSetup).toHaveBeenCalledWith({ code: '654321' })
    expect(amplify.updateMFAPreference).toHaveBeenCalledWith({ totp: 'PREFERRED' })
  })

  it('gives the access token, never the ID token, to the API', async () => {
    amplify.fetchAuthSession.mockResolvedValue({
      tokens: { accessToken: { toString: () => 'access' }, idToken: { toString: () => 'id' } },
    })

    await expect(createAmplifyAuth(CONFIG).getAccessToken()).resolves.toBe('access')
  })

  it('has no token when signed out', async () => {
    amplify.fetchAuthSession.mockResolvedValue({ tokens: undefined })

    await expect(createAmplifyAuth(CONFIG).getAccessToken()).resolves.toBeUndefined()
  })

  it('knows whether a user is signed in', async () => {
    amplify.getCurrentUser.mockResolvedValueOnce({ username: 'u' }).mockRejectedValueOnce(new Error('none'))
    const auth = createAmplifyAuth(CONFIG)

    await expect(auth.isSignedIn()).resolves.toBe(true)
    await expect(auth.isSignedIn()).resolves.toBe(false)
  })

  it('signs out of this browser only, which also revokes its refresh token', async () => {
    await createAmplifyAuth(CONFIG).signOut()

    expect(amplify.signOut).toHaveBeenCalledWith()
  })
})
