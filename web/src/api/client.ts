import type { Messages } from '../i18n/messages'

/**
 * A failed request. The code comes from the API's error envelope, or is the
 * client's own: `unavailable` for an answer that is not the envelope,
 * `throttled` for API Gateway's own "too many requests", `unreachable` and `unreachable_write` for none. The message is English and
 * for developers; people read errorMessage's words.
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
const THROTTLED = 'Too many requests right now. Try again in a minute.'
const UNAUTHORIZED = 401
const FORBIDDEN = 403
const NOT_FOUND = 404
const TOO_MANY_REQUESTS = 429
const SERVER_ERROR = 500

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function toApiError(status: number, body: unknown): ApiError {
  const error = isObject(body) ? (body as ErrorEnvelope).error : undefined
  if (typeof error?.code !== 'string' || typeof error.message !== 'string') {
    return status === TOO_MANY_REQUESTS ? new ApiError(status, 'throttled', THROTTLED) : new ApiError(status, 'unavailable', UNAVAILABLE)
  }
  // Client errors explain what to fix; server error text is for the logs, not the reader.
  return new ApiError(status, error.code, status >= SERVER_ERROR ? UNAVAILABLE : error.message)
}

const NO_CONTENT = 204
const UNREACHABLE = 'Could not reach the mail service. Check your connection.'
/** The change may have been made before the connection failed. */
const UNREACHABLE_WRITE = 'Could not reach the mail service, so the change may or may not have been made. Reload before trying again.'

/** Sends one request, and reads the API's envelope or throws an ApiError. */
async function call<T>(path: string, init: RequestInit, headers: Record<string, string>): Promise<ApiResult<T>> {
  let response: Response
  try {
    response = await fetch(path, {
      ...init,
      headers: { Accept: 'application/json', ...headers },
      // A token, or a code for a password, must never follow a redirect.
      redirect: 'error',
    })
  } catch (error) {
    if (init.signal?.aborted) {
      throw error
    }
    throw init.method ? new ApiError(0, 'unreachable_write', UNREACHABLE_WRITE) : new ApiError(0, 'unreachable', UNREACHABLE)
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

const JSON_BODY = { 'Content-Type': 'application/json' }

/** Posts to one of the few routes that need no sign-in. */
export function callPublicApi<T>(path: string, body: unknown): Promise<ApiResult<T>> {
  return call<T>(path, { method: 'POST', body: JSON.stringify(body) }, JSON_BODY)
}

export function createApiClient(getToken: TokenSource): ApiClient {
  async function request<T>(path: string, init: RequestInit, extraHeaders: Record<string, string> = {}): Promise<ApiResult<T>> {
    const token = await getToken()
    if (!token) {
      throw new ApiError(401, 'unauthorized', 'Sign in again.')
    }
    return call<T>(path, init, { Authorization: `Bearer ${token}`, ...extraHeaders })
  }

  return {
    get: <T>(path: string, signal?: AbortSignal) => request<T>(path, { signal }),
    send: <T>(method: WriteMethod, path: string, body?: unknown, options: SendOptions = {}) => {
      const key: Record<string, string> = options.idempotencyKey ? { 'Idempotency-Key': options.idempotencyKey } : {}
      return body === undefined
        ? request<T>(path, { method }, key)
        : request<T>(path, { method, body: JSON.stringify(body) }, { ...JSON_BODY, ...key })
    },
  }
}

/** Says what failed in the reader's language, by the error's code. */
export function errorMessage(error: unknown, words: Messages['errors']): string {
  if (!(error instanceof ApiError)) {
    return words.unknown
  }
  const codes: Readonly<Record<string, string>> = words.codes
  if (Object.hasOwn(codes, error.code)) {
    return codes[error.code]!
  }
  const detailed: Readonly<Record<string, (detail: string) => string>> = words.detailed
  if (error.status < SERVER_ERROR && Object.hasOwn(detailed, error.code)) {
    return detailed[error.code]!(error.message)
  }
  return unknownCode(error, words)
}

/** Words for a code this version of the app does not have, such as one an API of another version gives. */
function unknownCode({ status, message }: ApiError, words: Messages['errors']): string {
  if (status >= SERVER_ERROR) {
    return words.codes.unavailable
  }
  switch (status) {
    case TOO_MANY_REQUESTS:
      return words.codes.throttled
    case UNAUTHORIZED:
      return words.codes.unauthorized
    case FORBIDDEN:
      return words.detailed.forbidden(message)
    case NOT_FOUND:
      return words.codes.not_found
    default:
      return words.other(message)
  }
}
