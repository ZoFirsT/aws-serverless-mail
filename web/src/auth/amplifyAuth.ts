import { Amplify } from 'aws-amplify'
import {
  confirmSignIn,
  fetchAuthSession,
  fetchMFAPreference,
  getCurrentUser,
  setUpTOTP,
  signIn,
  signOut,
  updateMFAPreference,
  verifyTOTPSetup,
  type SignInOutput,
} from 'aws-amplify/auth'
import type { CognitoConfig } from '../config'
import { otpauthUri } from './totp'
import type { AuthService, SignInStep } from './types'

type NextStep = SignInOutput['nextStep']

/** `accountName` labels the entry in the authenticator app when Cognito asks for TOTP setup. */
function toStep(nextStep: NextStep, accountName: string): SignInStep {
  switch (nextStep.signInStep) {
    case 'DONE':
      return { kind: 'done' }
    case 'CONFIRM_SIGN_IN_WITH_NEW_PASSWORD_REQUIRED':
      return { kind: 'newPassword' }
    case 'CONFIRM_SIGN_IN_WITH_TOTP_CODE':
      return { kind: 'totp' }
    case 'CONTINUE_SIGN_IN_WITH_TOTP_SETUP': {
      const secret = nextStep.totpSetupDetails.sharedSecret
      return { kind: 'totpSetup', setup: { secret, uri: otpauthUri(secret, accountName) } }
    }
    default:
      return { kind: 'unsupported', detail: nextStep.signInStep }
  }
}

const ALREADY_SIGNED_IN = 'UserAlreadyAuthenticatedException'

async function isTotpPreferred(): Promise<boolean> {
  const preference = await fetchMFAPreference()
  return preference.enabled?.includes('TOTP') ?? false
}

/** How long a finished sign-in may wait for ensureTotpPreferred. */
const PREFERENCE_WAIT_MS = 3000

/**
 * The pool asks everyone for a code, but Cognito lists TOTP for an account only
 * once it is the preferred method. Setting it up during sign-in does not do
 * that, so Security said "off" (#114). The sign-in stands if this fails: the
 * next one tries again.
 */
async function ensureTotpPreferred(): Promise<void> {
  try {
    if (!(await isTotpPreferred())) {
      await updateMFAPreference({ totp: 'PREFERRED' })
    }
  } catch {
    // Only what Security shows is at stake; a code is asked for either way.
  }
}

/** Waits for work, but not longer than ms; it goes on by itself after that. */
async function waitAtMost(ms: number, work: Promise<void>): Promise<void> {
  let timer: ReturnType<typeof setTimeout> | undefined
  const timeout = new Promise<void>((resolve) => {
    timer = setTimeout(resolve, ms)
  })
  await Promise.race([work, timeout])
  clearTimeout(timer)
}

/** Cognito through Amplify: SRP only, so the password never leaves the browser. */
export function createAmplifyAuth(config: CognitoConfig): AuthService {
  // The email of the sign-in in progress, to label a TOTP entry if Cognito asks for one.
  let pendingEmail = ''
  Amplify.configure({
    Auth: {
      Cognito: { userPoolId: config.userPoolId, userPoolClientId: config.userPoolClientId, loginWith: { email: true } },
    },
  })
  return {
    async signIn(email, password) {
      pendingEmail = email.trim().toLowerCase()
      const input = { username: pendingEmail, password, options: { authFlowType: 'USER_SRP_AUTH' as const } }
      try {
        return toStep((await signIn(input)).nextStep, pendingEmail)
      } catch (error) {
        // Tokens left from a session the API no longer accepts block a new sign-in.
        if (!(error instanceof Error) || error.name !== ALREADY_SIGNED_IN) {
          throw error
        }
        await signOut()
        return toStep((await signIn(input)).nextStep, pendingEmail)
      }
    },
    async confirmNewPassword(password) {
      const { nextStep } = await confirmSignIn({ challengeResponse: password })
      return toStep(nextStep, pendingEmail)
    },
    async confirmTotp(code) {
      const { nextStep } = await confirmSignIn({ challengeResponse: code })
      const step = toStep(nextStep, pendingEmail)
      if (step.kind === 'done') {
        await waitAtMost(PREFERENCE_WAIT_MS, ensureTotpPreferred())
      }
      return step
    },
    async signOut() {
      pendingEmail = ''
      await signOut()
    },
    async getAccessToken() {
      const session = await fetchAuthSession()
      return session.tokens?.accessToken?.toString()
    },
    isTotpEnabled: isTotpPreferred,
    async startTotpSetup(accountName) {
      const { sharedSecret } = await setUpTOTP()
      return { secret: sharedSecret, uri: otpauthUri(sharedSecret, accountName) }
    },
    async verifyTotpSetup(code) {
      await verifyTOTPSetup({ code })
    },
    async preferTotp() {
      await updateMFAPreference({ totp: 'PREFERRED' })
    },
    async isSignedIn() {
      try {
        await getCurrentUser()
        return true
      } catch {
        return false
      }
    },
  }
}
