import { afterEach, describe, expect, it, vi } from 'vitest'
import { openDownload, saveTextFile } from './browser'

describe('openDownload', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('follows a presigned S3 link', () => {
    const assign = vi.fn()
    vi.stubGlobal('location', { assign })

    openDownload('https://bucket.s3.ap-southeast-1.amazonaws.com/inbound/x?X-Amz-Signature=abc')

    expect(assign).toHaveBeenCalledOnce()
  })

  it.each([
    'javascript:alert(1)',
    'http://bucket.s3.amazonaws.com/x',
    'https://evil.example/amazonaws.com',
    'https://amazonaws.com.evil.example/x',
    'not a url',
  ])('refuses %s', (url) => {
    const assign = vi.fn()
    vi.stubGlobal('location', { assign })

    expect(() => openDownload(url)).toThrow()
    expect(assign).not.toHaveBeenCalled()
  })
})

describe('saveTextFile', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    vi.useRealTimers()
  })

  it('downloads the text under the file name, then frees the link', async () => {
    vi.useFakeTimers()
    const created: Blob[] = []
    URL.createObjectURL = vi.fn((blob: Blob) => {
      created.push(blob)
      return 'blob:zone'
    })
    URL.revokeObjectURL = vi.fn()
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      expect(this.download).toBe('example.net.zone')
      expect(this.href).toBe('blob:zone')
    })

    saveTextFile('example.net.zone', '$ORIGIN example.net.\n')

    expect(click).toHaveBeenCalledOnce()
    expect(await created[0]?.text()).toBe('$ORIGIN example.net.\n')
    vi.runAllTimers()
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:zone')
  })
})
