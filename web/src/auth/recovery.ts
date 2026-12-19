import { callPublicApi } from '../api/client'

/** The way back in for someone who forgot the password, and so has no token (backend/internal/api/recovery.go). */
export interface PasswordRecovery {
  /** Asks for a code to the recovery address. It never says whether the account has one. */
  requestCode(email: string): Promise<void>
  /** Takes the code for a temporary password, which Cognito has the user replace at sign-in. */
  redeem(email: string, code: string): Promise<string>
}

export const passwordRecovery: PasswordRecovery = {
  async requestCode(email) {
    await callPublicApi('/api/recovery/code', { email })
  },
  async redeem(email, code) {
    const { data } = await callPublicApi<{ temporaryPassword: string }>('/api/recovery/password', { email, code })
    return data.temporaryPassword
  },
}
