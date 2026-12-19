import { describe, expect, it } from 'vitest'
import { th } from '../i18n/messages'
import { describeAuthError } from './errors'

function named(name: string, message = ''): Error {
  const error = new Error(message)
  error.name = name
  return error
}

describe('describeAuthError', () => {
  it.each([
    [named('NotAuthorizedException', 'Incorrect username or password.'), 'Incorrect email or password.'],
    [named('UserNotFoundException'), 'Incorrect email or password.'],
    [named('CodeMismatchException'), 'That code is not correct. Try the newest code from your app.'],
    [named('EnableSoftwareTokenMFAException'), 'That code is not correct. Try the newest code from your app.'],
    [named('LimitExceededException'), 'Too many attempts. Wait a few minutes and try again.'],
    [named('TooManyRequestsException'), 'Too many attempts. Wait a few minutes and try again.'],
    [named('PasswordResetRequiredException'), 'Your password must be reset. Contact your administrator.'],
  ])('explains %s', (error, message) => {
    expect(describeAuthError(error)).toBe(message)
  })

  it('explains a sign-in the guard refused without saying why', () => {
    const error = named('UserLambdaValidationException', 'PreTokenGeneration failed with error sign-in denied.')

    expect(describeAuthError(error)).toBe('This account cannot sign in. Contact your administrator.')
  })

  it("gives the password rules in the user's language, not Cognito's English text", () => {
    const error = named('InvalidPasswordException', 'Password does not conform to policy: Password not long enough')

    expect(describeAuthError(error)).toBe('That password is too weak. Use at least 12 characters, with upper and lower case letters and a number.')
    expect(describeAuthError(error, th.auth)).toContain('12')
  })

  it('falls back to a generic message for anything else', () => {
    expect(describeAuthError(new Error('socket hang up'))).toBe('Sign-in failed. Try again.')
    expect(describeAuthError('weird')).toBe('Sign-in failed. Try again.')
  })
})
