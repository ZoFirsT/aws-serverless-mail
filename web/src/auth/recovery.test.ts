import { afterEach, describe, expect, it, vi } from 'vitest'
import { passwordRecovery } from './recovery'

function reply(status: number, body: unknown): void {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify(body), { status })))
}

describe('passwordRecovery', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('asks for a code without a token', async () => {
    reply(202, { data: {} })

    await passwordRecovery.requestCode('alice@example.com')

    expect(fetch).toHaveBeenCalledWith('/api/recovery/code', {
      method: 'POST',
      body: '{"email":"alice@example.com"}',
      headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
      redirect: 'error',
    })
  })

  it('takes the code for a temporary password', async () => {
    reply(200, { data: { temporaryPassword: 'Temp-1' } })

    await expect(passwordRecovery.redeem('alice@example.com', '01ABCD23WXYZ')).resolves.toBe('Temp-1')
    expect(fetch).toHaveBeenCalledWith(
      '/api/recovery/password',
      expect.objectContaining({ body: '{"email":"alice@example.com","code":"01ABCD23WXYZ"}' }),
    )
  })

  it('says why a code was refused', async () => {
    reply(400, { error: { code: 'wrong_code', message: 'the code is wrong' } })

    await expect(passwordRecovery.redeem('alice@example.com', '01ABCD23WXYZ')).rejects.toMatchObject({ status: 400, code: 'wrong_code' })
  })
})
