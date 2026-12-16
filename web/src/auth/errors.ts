import { en, type Messages } from '../i18n/messages'

type AuthWord = keyof Messages['auth']

/** Cognito's errors, by name, as words the user reads. */
const WORDS: Readonly<Record<string, AuthWord>> = {
  NotAuthorizedException: 'wrongCredentials',
  UserNotFoundException: 'wrongCredentials',
  CodeMismatchException: 'wrongCode',
  // Cognito's name for a wrong first code while turning TOTP on.
  EnableSoftwareTokenMFAException: 'wrongCode',
  ExpiredCodeException: 'expiredCode',
  LimitExceededException: 'tooMany',
  TooManyRequestsException: 'tooMany',
  TooManyFailedAttemptsException: 'tooMany',
  PasswordResetRequiredException: 'resetRequired',
  // The sign-in guard (pre token generation) refused; the reason stays on the server.
  UserLambdaValidationException: 'cannotSignIn',
}

/** A message for the user; Cognito's own text is shown only where it says what to fix. */
export function describeAuthError(error: unknown, words: Messages['auth'] = en.auth): string {
  if (!(error instanceof Error)) {
    return words.signInFailed
  }
  if (error.name === 'InvalidPasswordException' && error.message) {
    return error.message
  }
  const word = WORDS[error.name]
  return word ? words[word] : words.signInFailed
}

const SETUP_WORDS: Readonly<Record<string, AuthWord>> = {
  // While signed in this means the session, not the password.
  NotAuthorizedException: 'sessionExpired',
  TotpNotOnError: 'totpNotOn',
}

/** Messages for setting up two-step verification while signed in. */
export function describeSetupError(error: unknown, words: Messages['auth'] = en.auth): string {
  if (error instanceof Error) {
    const word = SETUP_WORDS[error.name] ?? WORDS[error.name]
    if (word) {
      return words[word]
    }
  }
  return words.setupFailed
}
