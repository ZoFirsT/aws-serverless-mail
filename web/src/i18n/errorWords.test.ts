import { describe, expect, it } from 'vitest'
import { ApiError, errorMessage } from '../api/client'
import { enErrors, thErrors } from './errorWords'

const sources = import.meta.glob<string>(['../../../backend/internal/api/*.go', '!**/*_test.go'], {
  query: '?raw',
  import: 'default',
  eager: true,
})

/** The codes in `writeError(w, http.StatusX, "code", …)`, and in a table of `{err, "code", "message"}`. */
function codesOf(source: string): string[] {
  const patterns = [/http\.Status\w+,\s*"([^"]+)"/g, /\{[\w.]+, "([^"]+)", "/g]
  return patterns.flatMap((pattern) => [...source.matchAll(pattern)].map((match) => match[1]!))
}

describe('error words', () => {
  it('has words for every code the API answers with, and no others', () => {
    const answered = new Set(Object.values(sources).flatMap(codesOf))
    const worded = new Set([...Object.keys(enErrors.codes), ...Object.keys(enErrors.detailed)])
    const clientOnly = ['unreachable', 'unreachable_write', 'throttled', 'push_failed']

    expect(answered.size).toBeGreaterThan(30)
    expect([...answered].filter((code) => !worded.has(code))).toEqual([])
    expect([...worded].filter((code) => !answered.has(code) && !clientOnly.includes(code))).toEqual([])
  })

  it('reads every code the API writes: none comes from a variable, but for the table of domain conflicts', () => {
    const codes = Object.values(sources).flatMap((source) =>
      [...source.matchAll(/writeError\(w,\s*[\w.]+,\s*([^\s,]+),/g)].map((match) => match[1]!),
    )

    expect(codes.length).toBeGreaterThan(50)
    expect(codes.filter((code) => !code.startsWith('"'))).toEqual(['c.code'])
  })

  it('says a known code in the language, whatever the API wrote', () => {
    const error = new ApiError(409, 'address_taken', 'the address is already in use')

    expect(errorMessage(error, enErrors)).toBe('This address is already in use.')
    expect(errorMessage(error, thErrors)).toBe('ที่อยู่นี้มีคนใช้แล้ว')
  })

  it('keeps the detail of a code that covers many mistakes', () => {
    const error = new ApiError(400, 'invalid_message', 'recipient 2: not an address')

    expect(errorMessage(error, enErrors)).toBe('The message cannot be used as it is: recipient 2: not an address.')
    expect(errorMessage(error, thErrors)).toContain('(recipient 2: not an address)')
  })

  it('words a code it does not know by what kind of failure it is', () => {
    const said = (status: number, code = 'teapot') => errorMessage(new ApiError(status, code, 'short and stout'), thErrors)

    expect(said(400)).toBe(thErrors.other('short and stout'))
    expect(said(400, 'constructor')).toBe(thErrors.other('short and stout'))
    // An API a release behind the app still says conflict.
    expect(said(409, 'conflict')).toBe(thErrors.other('short and stout'))
    expect(said(401)).toBe(thErrors.codes.unauthorized)
    expect(said(403)).toBe(thErrors.detailed.forbidden('short and stout'))
    expect(said(404)).toBe(thErrors.codes.not_found)
    expect(said(429)).toBe(thErrors.codes.throttled)
    expect(said(502)).toBe(thErrors.codes.unavailable)
    expect(errorMessage(new TypeError('x is undefined'), thErrors)).toBe(thErrors.unknown)
  })
})
