import { describe, expect, it } from 'vitest'
import { formatSecret, qrDataUrl } from './totp'

describe('totp helpers', () => {
  it('groups the secret in fours so it is easy to type', () => {
    expect(formatSecret('ABCDEFGHIJKLMNOPQR')).toBe('ABCD EFGH IJKL MNOP QR')
  })

  it('draws the setup link as an SVG data URL, so no image comes from the network', async () => {
    const url = await qrDataUrl('otpauth://totp/Serverless%20Mail:a%40example.net?secret=ABC&issuer=Serverless%20Mail')

    expect(url.startsWith('data:image/svg+xml,')).toBe(true)
    expect(decodeURIComponent(url)).toContain('<svg')
  })
})
