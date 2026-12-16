/** Where to upload a file to send (POST /api/uploads, #18). */
export interface UploadTicket {
  readonly id: string
  readonly url: string
  readonly headers: Readonly<Record<string, string>>
  readonly expiresAt: string
}

const OK_MIN = 200
const OK_MAX = 299

/**
 * PUTs a file straight to the mail bucket with the signed link, reporting
 * progress from 0 to 1. XHR, not fetch: only XHR reports upload progress.
 * The link is signed for this file's size and type, and carries no token.
 */
export function putFile(ticket: UploadTicket, file: File, onProgress: (fraction: number) => void, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('PUT', ticket.url)
    for (const [name, value] of Object.entries(ticket.headers)) {
      xhr.setRequestHeader(name, value)
    }
    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable && event.total > 0) {
        onProgress(event.loaded / event.total)
      }
    }
    xhr.onload = () =>
      xhr.status >= OK_MIN && xhr.status <= OK_MAX ? resolve() : reject(new Error('The file could not be uploaded. Try again.'))
    xhr.onerror = () => reject(new Error('The file could not be uploaded. Check your connection.'))
    xhr.onabort = () => reject(new DOMException('The upload was cancelled.', 'AbortError'))
    signal.addEventListener('abort', () => xhr.abort(), { once: true })
    xhr.send(file)
  })
}
