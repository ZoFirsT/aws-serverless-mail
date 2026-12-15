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

export type WriteMethod = 'POST' | 'PUT' | 'PATCH' | 'DELETE'

export interface SendOptions {
  /** Makes a retried request count once: the API answers a repeat with the first result. */
  readonly idempotencyKey?: string
}

export interface ApiClient {
  get<T>(path: string, signal?: AbortSignal): Promise<ApiResult<T>>
  /** Sends a change; `body` goes as JSON. A 204 answers with `data: undefined`. */
  send<T>(method: WriteMethod, path: string, body?: unknown, options?: SendOptions): Promise<ApiResult<T>>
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

const NO_CONTENT = 204
const UNREACHABLE = 'Could not reach the mail service. Check your connection.'
/** The change may have been made before the connection failed. */
const UNREACHABLE_WRITE = 'Could not reach the mail service, so the change may or may not have been made. Reload before trying again.'

export function createApiClient(getToken: TokenSource): ApiClient {
  async function request<T>(path: string, init: RequestInit, extraHeaders: Record<string, string> = {}): Promise<ApiResult<T>> {
    const token = await getToken()
    if (!token) {
      throw new ApiError(401, 'unauthorized', 'Sign in again.')
    }
    let response: Response
    try {
      response = await fetch(path, {
        ...init,
        headers: { Authorization: `Bearer ${token}`, Accept: 'application/json', ...extraHeaders },
        // The token must never follow a redirect.
        redirect: 'error',
      })
    } catch (error) {
      if (init.signal?.aborted) {
        throw error
      }
      throw new ApiError(0, 'unavailable', init.method ? UNREACHABLE_WRITE : UNREACHABLE)
    }
    if (response.status === NO_CONTENT) {
      return { data: undefined as T, meta: {} }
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
  }

  return {
    get: <T>(path: string, signal?: AbortSignal) => request<T>(path, { signal }),
    send: <T>(method: WriteMethod, path: string, body?: unknown, options: SendOptions = {}) => {
      const key: Record<string, string> = options.idempotencyKey ? { 'Idempotency-Key': options.idempotencyKey } : {}
      return body === undefined
        ? request<T>(path, { method }, key)
        : request<T>(path, { method, body: JSON.stringify(body) }, { 'Content-Type': 'application/json', ...key })
    },
  }
}

/** API messages are written for users; anything else gets a generic line. */
export function errorMessage(error: unknown): string {
  return error instanceof ApiError ? error.message : 'Something went wrong. Try again.'
}
