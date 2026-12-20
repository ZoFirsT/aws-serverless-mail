import { vi } from 'vitest'
import { ApiError, type ApiClient, type ApiResult } from '../api/client'
import type { PasswordRecovery } from '../auth/recovery'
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

export function fakeRecovery(overrides: Partial<PasswordRecovery> = {}): PasswordRecovery {
  return {
    requestCode: vi.fn().mockResolvedValue(undefined),
    redeem: vi.fn().mockResolvedValue('Temp-1'),
    ...overrides,
  }
}

type FakeAnswer = ApiResult<unknown> | Error
type FakeApi = ApiClient & { get: ReturnType<typeof vi.fn>; send: ReturnType<typeof vi.fn> }

function answer(routes: Record<string, FakeAnswer>, key: string): ApiResult<unknown> {
  const found = routes[key]
  if (found instanceof Error) {
    throw found
  }
  if (!found) {
    throw new ApiError(404, 'not_found', `no fake answer for ${key}`)
  }
  return found
}

/**
 * Answers from a table: GET requests by path, writes by "METHOD path".
 * Anything not in the table is a 404.
 */
export function fakeApi(routes: Record<string, FakeAnswer>): FakeApi {
  const get = vi.fn(async (path: string) => answer(routes, path))
  const send = vi.fn(async (method: string, path: string) => answer(routes, `${method} ${path}`))
  return { get, send } as unknown as FakeApi
}

/**
 * Stubs matchMedia for a window that is narrow or not (useNarrow); returns a
 * function that changes it. Undo it with vi.unstubAllGlobals.
 */
export function fakeScreen(initial: { readonly narrow: boolean }): (next: { readonly narrow: boolean }) => void {
  let narrow = initial.narrow
  const listeners = new Set<() => void>()
  vi.stubGlobal('matchMedia', (query: string) => {
    const aboutWidth = query.includes('max-width')
    return {
      media: query,
      get matches() {
        return aboutWidth && narrow
      },
      addEventListener: (_: string, listener: () => void) => aboutWidth && listeners.add(listener),
      removeEventListener: (_: string, listener: () => void) => listeners.delete(listener),
    }
  })
  return (next) => {
    narrow = next.narrow
    listeners.forEach((listener) => listener())
  }
}
