import { randomBytes } from 'node:crypto'
import type { Page, Route } from '@playwright/test'

/** The fake pool the E2E server's /config.json names (internal/e2e). */
const region = 'ap-southeast-1'
const poolId = `${region}_e2e`
const clientId = 'e2e-client'
const issuer = `https://cognito-idp.${region}.amazonaws.com/${poolId}`

/**
 * Download links are signed for the regional S3 host, the only kind the web
 * opens (src/browser.ts); the in-process S3 of the E2E server serves them.
 */
const publicS3 = `https://s3.${region}.amazonaws.com`
const localS3 = process.env.E2E_S3_ORIGIN ?? 'http://127.0.0.1:9000'

/** Serves the regional S3 host from the local one, for download links. */
export async function localS3Downloads(page: Page) {
  await page.route(`${publicS3}/**`, async (route) => {
    const url = route.request().url().replace(publicS3, localS3)
    await route.fulfill({ response: await route.fetch({ url }) })
  })
}

/** Addresses the fake pool refuses, to test a failed sign-in. */
export const unknownUser = 'nobody@example.com'

const b64url = (value: object) => Buffer.from(JSON.stringify(value)).toString('base64url')

/** An unsigned JWT: Amplify reads the payload; the E2E server checks only the issuer. */
function jwt(payload: object): string {
  return `${b64url({ alg: 'RS256', kid: 'e2e' })}.${b64url(payload)}.${Buffer.from('e2e').toString('base64url')}`
}

/** The tokens of email; its sub is the one the E2E server links (e2e.SubFor). */
export function tokensFor(email: string) {
  const now = Math.floor(Date.now() / 1000)
  const sub = `e2e-${email.toLowerCase()}`
  const common = { sub, iss: issuer, iat: now, auth_time: now, exp: now + 3600 }
  return {
    AccessToken: jwt({ ...common, token_use: 'access', client_id: clientId, username: sub, scope: 'aws.cognito.signin.user.admin' }),
    IdToken: jwt({ ...common, token_use: 'id', aud: clientId, email, 'cognito:username': sub }),
    RefreshToken: 'e2e-refresh',
    ExpiresIn: 3600,
    TokenType: 'Bearer',
  }
}

function reply(route: Route, status: number, body: object, errorType?: string) {
  return route.fulfill({
    status,
    contentType: 'application/x-amz-json-1.1',
    headers: errorType ? { 'x-amzn-errortype': errorType } : {},
    body: JSON.stringify(errorType ? { __type: errorType, ...body } : body),
  })
}

export interface FakeCognitoOptions {
  /** Has the next password sign-in ask for a new password, as after a reset. */
  readonly temporaryPassword?: boolean
}

/**
 * Answers the Cognito calls Amplify makes. SRP sign-in needs no real
 * verifier: the server side never checks the client's proof, so any B and
 * salt let Amplify finish, and the second step returns tokens for the user.
 */
export async function fakeCognito(page: Page, { temporaryPassword = false }: FakeCognitoOptions = {}) {
  await page.route(`https://cognito-idp.${region}.amazonaws.com/**`, async (route) => {
    const target = route.request().headers()['x-amz-target']?.split('.').pop()
    const body = route.request().postDataJSON() as Record<string, any>
    switch (target) {
      case 'InitiateAuth': {
        const username = String(body.AuthParameters?.USERNAME ?? '')
        if (username === unknownUser) {
          return reply(route, 400, { message: 'Incorrect username or password.' }, 'NotAuthorizedException')
        }
        return reply(route, 200, {
          ChallengeName: 'PASSWORD_VERIFIER',
          ChallengeParameters: {
            SALT: randomBytes(16).toString('hex'),
            SECRET_BLOCK: randomBytes(64).toString('base64'),
            SRP_B: `1${randomBytes(255).toString('hex')}`,
            USERNAME: username,
            USER_ID_FOR_SRP: username,
          },
        })
      }
      case 'RespondToAuthChallenge':
        if (temporaryPassword && body.ChallengeName === 'PASSWORD_VERIFIER') {
          return reply(route, 200, {
            ChallengeName: 'NEW_PASSWORD_REQUIRED',
            Session: 'e2e-session',
            ChallengeParameters: {
              USER_ID_FOR_SRP: String(body.ChallengeResponses?.USERNAME ?? ''),
              requiredAttributes: '[]',
              userAttributes: '{}',
            },
          })
        }
        return reply(route, 200, {
          AuthenticationResult: tokensFor(String(body.ChallengeResponses?.USERNAME ?? '')),
          ChallengeParameters: {},
        })
      case 'GetUser':
        return reply(route, 200, { Username: 'e2e', UserAttributes: [], UserMFASettingList: [] })
      case 'GlobalSignOut':
      case 'RevokeToken':
        return reply(route, 200, {})
      default:
        return reply(route, 400, { message: `The fake pool does not serve ${target}` }, 'InvalidParameterException')
    }
  })
}
