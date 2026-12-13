import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, createApiClient } from './client'

function reply(status: number, body: unknown): void {
  const text = typeof body === 'string' ? body : JSON.stringify(body)
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(text, { status })))
}

describe('createApiClient', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('sends the access token and returns data and meta', async () => {
    reply(200, { data: [{ id: 'inbox' }], meta: { nextCursor: '7' } })
    const api = createApiClient(async () => 'token-1')

    const result = await api.get('/api/folders')

    expect(result).toEqual({ data: [{ id: 'inbox' }], meta: { nextCursor: '7' } })
    expect(fetch).toHaveBeenCalledWith('/api/folders', {
      headers: { Authorization: 'Bearer token-1', Accept: 'application/json' },
      signal: undefined,
    })
  })

  it('returns empty meta when the API sends none', async () => {
    reply(200, { data: { userId: 'u1' } })

    const result = await createApiClient(async () => 't').get('/api/me')

    expect(result.meta).toEqual({})
  })

  it('turns the error envelope into an ApiError with its code and status', async () => {
    reply(403, { error: { code: 'forbidden', message: 'account not active' } })

    const error = await createApiClient(async () => 't').get('/api/me').catch((e: unknown) => e)

    expect(error).toBeInstanceOf(ApiError)
    expect(error).toMatchObject({ status: 403, code: 'forbidden', message: 'account not active' })
  })

  it('passes the abort signal on, so a query that is no longer needed stops', async () => {
    reply(200, { data: {} })
    const controller = new AbortController()

    await createApiClient(async () => 't').get('/api/me', controller.signal)

    expect(fetch).toHaveBeenCalledWith('/api/me', expect.objectContaining({ signal: controller.signal }))
  })

  it('rejects a success response that is not the envelope', async () => {
    reply(200, '<html>login page</html>')

    const error = await createApiClient(async () => 't').get('/api/me').catch((e: unknown) => e)

    expect(error).toMatchObject({ status: 200, code: 'unavailable' })
  })

  it('does not show server error text for a 5xx', async () => {
    reply(500, { error: { code: 'internal', message: 'dynamodb: ValidationException on key PK' } })

    const error = await createApiClient(async () => 't').get('/api/me').catch((e: unknown) => e)

    expect(error).toMatchObject({ status: 500, code: 'internal' })
    expect((error as Error).message).not.toContain('dynamodb')
  })

  it('reports a body that is not the envelope as unavailable', async () => {
    reply(502, '<html>bad gateway</html>')

    const error = await createApiClient(async () => 't').get('/api/me').catch((e: unknown) => e)

    expect(error).toMatchObject({ status: 502, code: 'unavailable' })
  })

  it('reports a network failure as unavailable', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('Failed to fetch')))

    const error = await createApiClient(async () => 't').get('/api/me').catch((e: unknown) => e)

    expect(error).toMatchObject({ status: 0, code: 'unavailable' })
  })

  it('does not call the API without a token', async () => {
    reply(200, { data: {} })

    const error = await createApiClient(async () => undefined).get('/api/me').catch((e: unknown) => e)

    expect(error).toMatchObject({ status: 401, code: 'unauthorized' })
    expect(fetch).not.toHaveBeenCalled()
  })
})
