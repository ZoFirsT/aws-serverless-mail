import { describe, expect, it } from 'vitest'
import { formatAdminRoute, isAdminPath, isLocalPart, parseAdminRoute } from './routes'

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
    ['/admin/domains/example.net/users', { domain: 'example.net', tab: 'users' }],
    ['/admin/domains/example.net/aliases', { domain: 'example.net', tab: 'aliases' }],
    ['/admin/domains/example.net/audit', { domain: 'example.net', tab: 'audit' }],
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

  it.each([
    ['sales', true],
    ['first.last', true],
    ['a+b', true],
    ['x-1_y', true],
    ['Sales', false],
    ['.sales', false],
    ['a..b', false],
    ['a b', false],
    ['', false],
    ['a'.repeat(65), false],
  ])('isLocalPart(%s) = %s', (local, want) => {
    expect(isLocalPart(local)).toBe(want)
  })
})
