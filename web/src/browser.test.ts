import { afterEach, describe, expect, it, vi } from 'vitest'
import { openDownload } from './browser'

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
