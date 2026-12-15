import { describe, expect, it } from 'vitest'
import { formatAdminRoute, isAdminPath, parseAdminRoute } from './routes'

describe('admin routes', () => {
  it.each([
    ['/admin', true],
    ['/admin/', true],
    ['/admin/domains/example.net', true],
    ['/administrator', false],
    ['/mail/admin', false],
    ['/', false],
  ])('isAdminPath(%s) = %s', (path, want) => {
    expect(isAdminPath(path)).toBe(want)
  })

  it.each([
    ['/admin', { tab: 'overview' }],
    ['/admin/domains', { tab: 'overview' }],
    ['/admin/domains/example.net', { domain: 'example.net', tab: 'overview' }],
    ['/admin/domains/mail.example.net/dns', { domain: 'mail.example.net', tab: 'dns' }],
    ['/admin/domains/example.net/unknown', { domain: 'example.net', tab: 'overview' }],
    ['/admin/domains/EXAMPLE.net', { tab: 'overview' }],
    ['/admin/domains/..', { tab: 'overview' }],
    ['/admin/domains/example..net', { tab: 'overview' }],
    ['/admin/domains/-bad.example', { tab: 'overview' }],
    ['/admin/domains/%2e%2e', { tab: 'overview' }],
  ])('parseAdminRoute(%s)', (path, want) => {
    expect(parseAdminRoute(path)).toEqual(want)
  })

  it.each([
    [{ tab: 'overview' as const }, '/admin'],
    [{ domain: 'example.net', tab: 'overview' as const }, '/admin/domains/example.net'],
    [{ domain: 'example.net', tab: 'dns' as const }, '/admin/domains/example.net/dns'],
  ])('formatAdminRoute(%o) = %s', (route, want) => {
    expect(formatAdminRoute(route)).toBe(want)
    expect(parseAdminRoute(want)).toEqual(route)
  })
})
