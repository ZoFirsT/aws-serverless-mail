import { Amplify } from 'aws-amplify'
import { confirmSignIn, fetchAuthSession, getCurrentUser, signIn, signOut } from 'aws-amplify/auth'
import type { AppConfig } from '../config'
import type { AuthService, SignInStep } from './types'

function toStep(signInStep: string): SignInStep {
  switch (signInStep) {
    case 'DONE':
      return { kind: 'done' }
    case 'CONFIRM_SIGN_IN_WITH_NEW_PASSWORD_REQUIRED':
      return { kind: 'newPassword' }
    case 'CONFIRM_SIGN_IN_WITH_TOTP_CODE':
      return { kind: 'totp' }
    default:
      return { kind: 'unsupported', detail: signInStep }
  }
}

/** Cognito through Amplify: SRP only, so the password never leaves the browser. */
export function createAmplifyAuth(config: AppConfig): AuthService {
  Amplify.configure({
    Auth: {
      Cognito: { userPoolId: config.userPoolId, userPoolClientId: config.userPoolClientId, loginWith: { email: true } },
    },
  })
  return {
    async signIn(email, password) {
      const { nextStep } = await signIn({
        username: email.trim().toLowerCase(),
        password,
        options: { authFlowType: 'USER_SRP_AUTH' },
      })
      return toStep(nextStep.signInStep)
    },
    async confirmNewPassword(password) {
      const { nextStep } = await confirmSignIn({ challengeResponse: password })
      return toStep(nextStep.signInStep)
    },
    async confirmTotp(code) {
      const { nextStep } = await confirmSignIn({ challengeResponse: code })
      return toStep(nextStep.signInStep)
    },
    async signOut() {
      await signOut()
    },
    async getAccessToken() {
      const session = await fetchAuthSession()
      return session.tokens?.accessToken?.toString()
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
