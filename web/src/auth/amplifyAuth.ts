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
import type { AppConfig } from '../config'
import { TOTP_ISSUER } from './totp'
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
      const details = nextStep.totpSetupDetails
      return {
        kind: 'totpSetup',
        setup: { secret: details.sharedSecret, uri: details.getSetupUri(TOTP_ISSUER, accountName).toString() },
      }
    }
    default:
      return { kind: 'unsupported', detail: nextStep.signInStep }
  }
}

const ALREADY_SIGNED_IN = 'UserAlreadyAuthenticatedException'

/** Cognito through Amplify: SRP only, so the password never leaves the browser. */
export function createAmplifyAuth(config: AppConfig): AuthService {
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
      return toStep(nextStep, pendingEmail)
    },
    async signOut() {
      await signOut()
    },
    async getAccessToken() {
      const session = await fetchAuthSession()
      return session.tokens?.accessToken?.toString()
    },
    async isTotpEnabled() {
      const preference = await fetchMFAPreference()
      return preference.enabled?.includes('TOTP') ?? false
    },
    async startTotpSetup(accountName) {
      const details = await setUpTOTP()
      return { secret: details.sharedSecret, uri: details.getSetupUri(TOTP_ISSUER, accountName).toString() }
    },
    async finishTotpSetup(code) {
      await verifyTOTPSetup({ code })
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
