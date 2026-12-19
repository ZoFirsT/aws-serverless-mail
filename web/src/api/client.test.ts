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
      redirect: 'error',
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

  it('says when API Gateway turns requests away for now', async () => {
    reply(429, { message: 'Too Many Requests' })

    const error = await createApiClient(async () => 't').get('/api/me').catch((e: unknown) => e)

    expect(error).toMatchObject({ status: 429, code: 'throttled' })
  })

  it('tells no answer from an answer that failed', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('Failed to fetch')))

    const error = await createApiClient(async () => 't').get('/api/me').catch((e: unknown) => e)

    expect(error).toMatchObject({ status: 0, code: 'unreachable' })
  })

  it('does not call the API without a token', async () => {
    reply(200, { data: {} })

    const error = await createApiClient(async () => undefined).get('/api/me').catch((e: unknown) => e)

    expect(error).toMatchObject({ status: 401, code: 'unauthorized' })
    expect(fetch).not.toHaveBeenCalled()
  })

  describe('send', () => {
    it('sends a JSON body with the method and returns data and meta', async () => {
      reply(201, { data: { name: 'new.example' }, meta: {} })
      const api = createApiClient(async () => 'token-1')

      const result = await api.send('POST', '/api/admin/domains', { name: 'new.example' })

      expect(result).toEqual({ data: { name: 'new.example' }, meta: {} })
      expect(fetch).toHaveBeenCalledWith('/api/admin/domains', {
        method: 'POST',
        headers: { Authorization: 'Bearer token-1', Accept: 'application/json', 'Content-Type': 'application/json' },
        body: '{"name":"new.example"}',
        redirect: 'error',
      })
    })

    it('sends an idempotency key as a header, so a retry is not done twice', async () => {
      reply(202, { data: { id: '01OUT' }, meta: {} })

      await createApiClient(async () => 't').send('POST', '/api/send', { subject: 'Hi' }, { idempotencyKey: 'key-1' })

      expect(fetch).toHaveBeenCalledWith('/api/send', {
        method: 'POST',
        headers: { Authorization: 'Bearer t', Accept: 'application/json', 'Content-Type': 'application/json', 'Idempotency-Key': 'key-1' },
        body: '{"subject":"Hi"}',
        redirect: 'error',
      })
    })

    it('sends no body or content type when there is nothing to send', async () => {
      vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(null, { status: 204 })))

      const result = await createApiClient(async () => 't').send('DELETE', '/api/admin/domains/a.example/aliases/x')

      expect(result).toEqual({ data: undefined, meta: {} })
      expect(fetch).toHaveBeenCalledWith('/api/admin/domains/a.example/aliases/x', {
        method: 'DELETE',
        headers: { Authorization: 'Bearer t', Accept: 'application/json' },
        redirect: 'error',
      })
    })

    it('turns the error envelope into an ApiError the form can show', async () => {
      reply(409, { error: { code: 'not_verified', message: 'SES has not verified the domain' } })

      const error = await createApiClient(async () => 't').send('PATCH', '/api/admin/domains/a.example', { status: 'ACTIVE' }).catch((e: unknown) => e)

      expect(error).toMatchObject({ status: 409, code: 'not_verified', message: 'SES has not verified the domain' })
    })

    it('does not call the API without a token', async () => {
      vi.stubGlobal('fetch', vi.fn())

      const error = await createApiClient(async () => undefined).send('POST', '/api/admin/domains', {}).catch((e: unknown) => e)

      expect(error).toMatchObject({ status: 401 })
      expect(fetch).not.toHaveBeenCalled()
    })

    it('tells no answer from an answer that failed', async () => {
      vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('Failed to fetch')))

      const error = await createApiClient(async () => 't').send('POST', '/api/admin/domains', {}).catch((e: unknown) => e)

      expect(error).toMatchObject({ status: 0, code: 'unreachable_write', message: expect.stringContaining('may or may not') })
    })
  })
})
