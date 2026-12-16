import { afterEach, describe, expect, it, vi } from 'vitest'
import { putFile } from './upload'

/** Records what putFile asks of XHR, and lets each test answer. */
class FakeXHR {
  static last: FakeXHR
  method = ''
  url = ''
  headers: Record<string, string> = {}
  body: unknown
  status = 0
  aborted = false
  upload: { onprogress?: (e: { lengthComputable: boolean; loaded: number; total: number }) => void } = {}
  onload?: () => void
  onerror?: () => void
  onabort?: () => void
  constructor() {
    FakeXHR.last = this
  }
  open(method: string, url: string) {
    this.method = method
    this.url = url
  }
  setRequestHeader(name: string, value: string) {
    this.headers[name] = value
  }
  send(body: unknown) {
    this.body = body
  }
  abort() {
    this.aborted = true
    this.onabort?.()
  }
}

const TICKET = { id: 'U1', url: 'https://bucket.example/u?sig', headers: { 'Content-Type': 'application/pdf' }, expiresAt: '' }

describe('putFile', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('PUTs the file with the signed headers, reporting progress', async () => {
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    const file = new File(['%PDF'], 'a.pdf', { type: 'application/pdf' })
    const progress: number[] = []

    const done = putFile(TICKET, file, (p) => progress.push(p), new AbortController().signal)
    const xhr = FakeXHR.last
    xhr.upload.onprogress?.({ lengthComputable: true, loaded: 2, total: 4 })
    xhr.status = 200
    xhr.onload?.()
    await done

    expect([xhr.method, xhr.url, xhr.headers, xhr.body]).toEqual(['PUT', TICKET.url, TICKET.headers, file])
    expect(progress).toEqual([0.5])
  })

  it('fails on a refusal or a lost connection, and stops when cancelled', async () => {
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    const file = new File(['x'], 'a.pdf')

    const refused = putFile(TICKET, file, () => undefined, new AbortController().signal)
    FakeXHR.last.status = 403
    FakeXHR.last.onload?.()
    await expect(refused).rejects.toThrow('could not be uploaded')

    const lost = putFile(TICKET, file, () => undefined, new AbortController().signal)
    FakeXHR.last.onerror?.()
    await expect(lost).rejects.toThrow('Check your connection')

    const controller = new AbortController()
    const cancelled = putFile(TICKET, file, () => undefined, controller.signal)
    controller.abort()
    await expect(cancelled).rejects.toThrow('cancelled')
    expect(FakeXHR.last.aborted).toBe(true)
  })
})
