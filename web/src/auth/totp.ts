import QRCode from 'qrcode'

/** The issuer name that authenticator apps show next to the account. */
export const TOTP_ISSUER = 'Serverless Mail'
const SECRET_GROUP = /.{1,4}/g

export function formatSecret(secret: string): string {
  return (secret.match(SECRET_GROUP) ?? []).join(' ')
}

/**
 * The QR code as an SVG data URL. It is drawn in the browser, so the secret
 * never goes to a QR service, and the page CSP (img-src data:) allows it.
 */
export async function qrDataUrl(uri: string): Promise<string> {
  const svg = await QRCode.toString(uri, { type: 'svg', errorCorrectionLevel: 'M', margin: 1 })
  return `data:image/svg+xml,${encodeURIComponent(svg)}`
}
