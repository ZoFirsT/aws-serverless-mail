/**
 * Codes from the API's error envelope (unauthorized, forbidden, bad_request,
 * not_found, internal); `unavailable` also covers network failures and
 * answers that are not the envelope.
 */
export class ApiError extends Error {
  readonly status: number
  readonly code: string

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
  get<T>(path: string, signal?: AbortSignal): Promise<ApiResult<T>>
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

const UNAVAILABLE = 'The mail service is not available. Try again later.'
const SERVER_ERROR = 500

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function toApiError(status: number, body: unknown): ApiError {
  const error = isObject(body) ? (body as ErrorEnvelope).error : undefined
  if (typeof error?.code !== 'string' || typeof error.message !== 'string') {
    return new ApiError(status, 'unavailable', UNAVAILABLE)
  }
  // Client errors explain what to fix; server error text is for the logs, not the reader.
  return new ApiError(status, error.code, status >= SERVER_ERROR ? UNAVAILABLE : error.message)
}

export function createApiClient(getToken: TokenSource): ApiClient {
  return {
    async get<T>(path: string, signal?: AbortSignal): Promise<ApiResult<T>> {
      const token = await getToken()
      if (!token) {
        throw new ApiError(401, 'unauthorized', 'Sign in again.')
      }
      let response: Response
      try {
        response = await fetch(path, {
          headers: { Authorization: `Bearer ${token}`, Accept: 'application/json' },
          signal,
        })
      } catch (error) {
        if (signal?.aborted) {
          throw error
        }
        throw new ApiError(0, 'unavailable', 'Could not reach the mail service. Check your connection.')
      }
      const body = await readJson(response)
      if (!response.ok) {
        throw toApiError(response.status, body)
      }
      if (!isObject(body) || !('data' in body)) {
        throw new ApiError(response.status, 'unavailable', UNAVAILABLE)
      }
      const meta = isObject(body.meta) ? body.meta : {}
      return { data: body.data as T, meta }
    },
  }
}
