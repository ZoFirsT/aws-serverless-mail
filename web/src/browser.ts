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

/** Saves text the page already holds (a DNS zone file, say) as a download. */
export function saveTextFile(filename: string, text: string): void {
  const url = URL.createObjectURL(new Blob([text], { type: 'text/plain;charset=utf-8' }))
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.append(link)
  link.click()
  link.remove()
  // Some browsers read the link after click returns.
  setTimeout(() => URL.revokeObjectURL(url), 0)
}
