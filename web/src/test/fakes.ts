import { vi } from 'vitest'
import { ApiError, type ApiClient, type ApiResult } from '../api/client'
import type { AuthService, SignInStep } from '../auth/types'

export function fakeAuth(overrides: Partial<AuthService> = {}): AuthService {
  const done: SignInStep = { kind: 'done' }
  return {
    signIn: vi.fn().mockResolvedValue(done),
    confirmNewPassword: vi.fn().mockResolvedValue(done),
    confirmTotp: vi.fn().mockResolvedValue(done),
    signOut: vi.fn().mockResolvedValue(undefined),
    getAccessToken: vi.fn().mockResolvedValue('token'),
    isSignedIn: vi.fn().mockResolvedValue(true),
    isTotpEnabled: vi.fn().mockResolvedValue(false),
    startTotpSetup: vi.fn().mockResolvedValue({ secret: 'ABCDEFGHIJKLMNOP', uri: 'otpauth://totp/x?secret=ABCDEFGHIJKLMNOP' }),
    verifyTotpSetup: vi.fn().mockResolvedValue(undefined),
    preferTotp: vi.fn().mockResolvedValue(undefined),
    ...overrides,
  }
}

/** Answers GET requests from a table of paths; anything else is a 404. */
export function fakeApi(routes: Record<string, ApiResult<unknown> | Error>): ApiClient & { get: ReturnType<typeof vi.fn> } {
  const get = vi.fn(async (path: string) => {
    const answer = routes[path]
    if (answer instanceof Error) {
      throw answer
    }
    if (!answer) {
      throw new ApiError(404, 'not_found', `no fake answer for ${path}`)
    }
    return answer
  })
  return { get } as ApiClient & { get: typeof get }
}
