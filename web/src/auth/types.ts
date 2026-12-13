/** What an authenticator app needs: the shared secret and the otpauth:// link for the QR code. */
export interface TotpSetupInfo {
  readonly secret: string
  readonly uri: string
}

/** What the sign-in screen must ask for next. */
export type SignInStep =
  | { readonly kind: 'done' }
  | { readonly kind: 'newPassword' }
  | { readonly kind: 'totp' }
  | { readonly kind: 'totpSetup'; readonly setup: TotpSetupInfo }
  | { readonly kind: 'unsupported'; readonly detail: string }

/** The app's view of Cognito; tests give the screens a fake. */
export interface AuthService {
  signIn(email: string, password: string): Promise<SignInStep>
  confirmNewPassword(password: string): Promise<SignInStep>
  /** Answers both a TOTP code step and the TOTP setup step of sign-in. */
  confirmTotp(code: string): Promise<SignInStep>
  signOut(): Promise<void>
  getAccessToken(): Promise<string | undefined>
  isSignedIn(): Promise<boolean>
  isTotpEnabled(): Promise<boolean>
  /** Starts adding TOTP for the signed-in user; `accountName` labels the entry in the app. */
  startTotpSetup(accountName: string): Promise<TotpSetupInfo>
  /** Checks the first code from the app. A code works once, so a retry after this goes to preferTotp. */
  verifyTotpSetup(code: string): Promise<void>
  /** Makes the verified TOTP the user's MFA method. */
  preferTotp(): Promise<void>
}
