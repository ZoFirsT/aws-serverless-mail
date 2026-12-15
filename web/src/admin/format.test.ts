import { describe, expect, it } from 'vitest'
import { formatAuditTime, formatBytes, formatUsage, gibToQuota, plainText, quotaToGib, sameQuota } from './format'

const GIB = 1024 ** 3

describe('admin format', () => {
  it.each([
    [0, '0 B'],
    [512, '512 B'],
    [2048, '2 KiB'],
    [300 * 1024 ** 2, '300 MiB'],
    [5 * GIB, '5 GiB'],
    [1.5 * GIB, '1.5 GiB'],
  ])('formatBytes(%d) = %s', (bytes, want) => {
    expect(formatBytes(bytes)).toBe(want)
  })

  it('shows usage against the quota, 0 being unlimited', () => {
    expect(formatUsage(GIB, 5 * GIB)).toBe('1 GiB of 5 GiB')
    expect(formatUsage(0, 0)).toBe('0 B of unlimited')
  })

  it.each([
    ['5', 5 * GIB],
    ['0', 0],
    ['0.5', GIB / 2],
    [' 10 ', 10 * GIB],
    ['', undefined],
    ['-1', undefined],
    ['five', undefined],
    ['1e3', undefined],
    ['2000000', undefined],
  ])('gibToQuota(%s) = %s', (input, want) => {
    expect(gibToQuota(input)).toBe(want)
  })

  it('shows a stored quota in GiB', () => {
    expect(quotaToGib(5 * GIB)).toBe('5')
    expect(quotaToGib(1.25 * GIB)).toBe('1.25')
    expect(quotaToGib(1024 ** 2)).toBe(String(1 / 1024))
  })

  it('knows a quota typed another way is the same quota', () => {
    expect(sameQuota('5', 5 * GIB)).toBe(true)
    expect(sameQuota('5.0', 5 * GIB)).toBe(true)
    expect(sameQuota('6', 5 * GIB)).toBe(false)
    expect(sameQuota('5.12', Math.round(5.123 * GIB))).toBe(true)
  })

  it('shows hidden characters in text others wrote', () => {
    expect(plainText('a\u202Eb\u200Bc\nd')).toBe('a\uFFFDb\uFFFDc\uFFFDd')
    expect(plainText('plain@example.net')).toBe('plain@example.net')
  })

  it('formats an audit time, or shows what it got', () => {
    expect(formatAuditTime('2026-12-15T02:14:57Z', 'en-GB')).toContain('2026')
    expect(formatAuditTime('not a date')).toBe('not a date')
  })
})
