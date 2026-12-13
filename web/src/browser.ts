/** Presigned links for the raw message always point at S3 over HTTPS. */
const S3_HOST_SUFFIX = '.amazonaws.com'

function isPresignedS3Url(url: string): boolean {
  try {
    const parsed = new URL(url)
    return parsed.protocol === 'https:' && parsed.hostname.endsWith(S3_HOST_SUFFIX)
  } catch {
    return false
  }
}

/**
 * Starts a download from a presigned link. The object is served as an
 * attachment, so the page stays where it is. Anything that is not an S3 link
 * is refused, so a bad API answer cannot send the window elsewhere.
 */
export function openDownload(url: string): void {
  if (!isPresignedS3Url(url)) {
    throw new Error('Refusing to open a download link that is not on S3')
  }
  window.location.assign(url)
}
