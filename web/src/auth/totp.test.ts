import { describe, expect, it } from 'vitest'
import { formatSecret, otpauthUri, qrDataUrl } from './totp'

describe('totp helpers', () => {
  it('groups the secret in fours so it is easy to type', () => {
    expect(formatSecret('ABCDEFGHIJKLMNOPQR')).toBe('ABCD EFGH IJKL MNOP QR')
  })

  it('builds the otpauth link with every part encoded, so an odd address cannot change the secret', () => {
    const uri = new URL(otpauthUri('SECRET234', 'a&secret=EVIL#x@example.net'))

    expect(uri.protocol).toBe('otpauth:')
    expect(uri.searchParams.getAll('secret')).toEqual(['SECRET234'])
    expect(uri.searchParams.get('issuer')).toBe('Serverless Mail')
    expect(uri.host).toBe('totp')
    expect(decodeURIComponent(uri.pathname)).toBe('/Serverless Mail:a&secret=EVIL#x@example.net')
  })

  it('draws the setup link as an SVG data URL, so no image comes from the network', async () => {
    const url = await qrDataUrl('otpauth://totp/Serverless%20Mail:a%40example.net?secret=ABC&issuer=Serverless%20Mail')

    expect(url.startsWith('data:image/svg+xml,')).toBe(true)
    expect(decodeURIComponent(url)).toContain('<svg')
  })
})
