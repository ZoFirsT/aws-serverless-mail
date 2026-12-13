/** Codes from the API's error envelope; `unavailable` also covers network failures. */
export type ApiErrorCode = 'unauthorized' | 'forbidden' | 'bad_request' | 'not_found' | 'unavailable' | 'internal'

export class ApiError extends Error {
  readonly status: number
  readonly code: ApiErrorCode | string

  constructor(status: number, code: string, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}

export interface ApiResult<T> {
  readonly data: T
  readonly meta: Readonly<Record<string, unknown>>
}

export interface ApiClient {
  get<T>(path: string): Promise<ApiResult<T>>
}

/** Returns the current access token, or undefined when the user is signed out. */
export type TokenSource = () => Promise<string | undefined>

interface ErrorEnvelope {
  error?: { code?: unknown; message?: unknown }
}

async function readJson(response: Response): Promise<unknown> {
  try {
    return await response.json()
  } catch {
    return undefined
  }
}

function toApiError(status: number, body: unknown): ApiError {
  const error = (body as ErrorEnvelope | undefined)?.error
  if (typeof error?.code === 'string' && typeof error.message === 'string') {
    return new ApiError(status, error.code, error.message)
  }
  return new ApiError(status, 'unavailable', 'The mail service is not available. Try again later.')
}

export function createApiClient(getToken: TokenSource): ApiClient {
  return {
    async get<T>(path: string): Promise<ApiResult<T>> {
      const token = await getToken()
      if (!token) {
        throw new ApiError(401, 'unauthorized', 'Sign in again.')
      }
      let response: Response
      try {
        response = await fetch(path, { headers: { Authorization: `Bearer ${token}`, Accept: 'application/json' } })
      } catch {
        throw new ApiError(0, 'unavailable', 'Could not reach the mail service. Check your connection.')
      }
      const body = await readJson(response)
      if (!response.ok) {
        throw toApiError(response.status, body)
      }
      const envelope = body as { data: T; meta?: Record<string, unknown> }
      return { data: envelope.data, meta: envelope.meta ?? {} }
    },
  }
}
