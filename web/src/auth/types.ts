/** What the sign-in screen must ask for next. */
export type SignInStep =
  | { readonly kind: 'done' }
  | { readonly kind: 'newPassword' }
  | { readonly kind: 'totp' }
  | { readonly kind: 'unsupported'; readonly detail: string }

/** The app's view of Cognito; tests give the screens a fake. */
export interface AuthService {
  signIn(email: string, password: string): Promise<SignInStep>
  confirmNewPassword(password: string): Promise<SignInStep>
  confirmTotp(code: string): Promise<SignInStep>
  signOut(): Promise<void>
  getAccessToken(): Promise<string | undefined>
  isSignedIn(): Promise<boolean>
}
