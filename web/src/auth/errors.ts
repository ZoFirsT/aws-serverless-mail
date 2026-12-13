const WRONG_CREDENTIALS = 'Incorrect email or password.'
const TOO_MANY = 'Too many attempts. Wait a few minutes and try again.'
const GENERIC = 'Sign-in failed. Try again.'

const MESSAGES: Readonly<Record<string, string>> = {
  NotAuthorizedException: WRONG_CREDENTIALS,
  UserNotFoundException: WRONG_CREDENTIALS,
  CodeMismatchException: 'That code is not correct. Try the newest code from your app.',
  // Cognito's name for a wrong first code while turning TOTP on.
  EnableSoftwareTokenMFAException: 'That code is not correct. Try the newest code from your app.',
  ExpiredCodeException: 'That code has expired. Try the newest code from your app.',
  LimitExceededException: TOO_MANY,
  TooManyRequestsException: TOO_MANY,
  TooManyFailedAttemptsException: TOO_MANY,
  PasswordResetRequiredException: 'Your password must be reset. Contact your administrator.',
  // The sign-in guard (pre token generation) refused; the reason stays on the server.
  UserLambdaValidationException: 'This account cannot sign in. Contact your administrator.',
}

/** A message for the user; Cognito's own text is shown only where it says what to fix. */
export function describeAuthError(error: unknown): string {
  if (!(error instanceof Error)) {
    return GENERIC
  }
  if (error.name === 'InvalidPasswordException' && error.message) {
    return error.message
  }
  return MESSAGES[error.name] ?? GENERIC
}

const SETUP_MESSAGES: Readonly<Record<string, string>> = {
  // While signed in this means the session, not the password.
  NotAuthorizedException: 'Your session has expired. Sign out and sign in again.',
  TotpNotOnError: 'Two-step verification did not turn on. Try again.',
}

/** Messages for setting up two-step verification while signed in. */
export function describeSetupError(error: unknown): string {
  if (error instanceof Error) {
    const message = SETUP_MESSAGES[error.name] ?? MESSAGES[error.name]
    if (message) {
      return message
    }
  }
  return 'Could not turn on two-step verification. Try again.'
}
