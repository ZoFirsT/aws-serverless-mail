import { afterEach, describe, expect, it, vi } from 'vitest'
import { loadConfig } from './config'

const VALID = { region: 'ap-southeast-1', userPoolId: 'ap-southeast-1_abc123', userPoolClientId: 'client123', passwordRecovery: true }

function respondWith(body: unknown, init: ResponseInit = {}): void {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify(body), init)))
}

describe('loadConfig', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('reads the Cognito settings that the deployment publishes', async () => {
    respondWith(VALID)

    const config = await loadConfig()

    expect(config).toEqual(VALID)
    expect(fetch).toHaveBeenCalledWith('/config.json', { cache: 'no-store' })
  })

  it('offers no password recovery unless the deployment says so', async () => {
    respondWith({ ...VALID, passwordRecovery: undefined })

    expect(await loadConfig()).toMatchObject({ passwordRecovery: false })
  })

  it('fails with a clear message when the file is missing', async () => {
    respondWith('not found', { status: 404 })

    await expect(loadConfig()).rejects.toThrow(/config\.json.*404/)
  })

  it.each([
    ['a missing pool', { ...VALID, userPoolId: undefined }],
    ['a pool from another region', { ...VALID, userPoolId: 'us-east-1_abc' }],
    ['an empty client', { ...VALID, userPoolClientId: '' }],
    ['not an object', ['a']],
  ])('rejects %s', async (_name, body) => {
    respondWith(body)

    await expect(loadConfig()).rejects.toThrow(/config\.json/)
  })
})
