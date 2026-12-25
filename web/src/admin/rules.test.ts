import { describe, expect, it } from 'vitest'
import { isDrastic, localOf, parseRole, parseStatus, parseTargets, userPermissions } from './rules'
import type { DirectoryUser } from './types'

const USER: DirectoryUser = {
  userId: 'u2',
  email: 'alice@example.net',
  role: 'USER',
  status: 'ACTIVE',
  quotaBytes: 0,
  usedBytes: 0,
  signIn: true,
}

describe('userPermissions', () => {
  const domainAdmin = { userId: 'u1', isSuperAdmin: false }
  const superAdmin = { userId: 'u1', isSuperAdmin: true }

  it.each([
    ['a user, by a domain admin', domainAdmin, USER, { principal: true, quota: false, remove: true }],
    ['a user, by a super admin', superAdmin, USER, { principal: true, quota: true, remove: true }],
    ['themselves', domainAdmin, { ...USER, userId: 'u1' }, { principal: false, quota: false, remove: false }],
    ['a super admin, by a super admin', superAdmin, { ...USER, role: 'SUPER_ADMIN' as const }, { principal: false, quota: true, remove: false }],
    ['a mailbox with no sign-in', domainAdmin, { ...USER, signIn: false, role: undefined }, { principal: false, quota: false, remove: true }],
    ['a mailbox with no sign-in, by a super admin', superAdmin, { ...USER, signIn: false, role: undefined }, { principal: false, quota: true, remove: true }],
    ['another domain admin', domainAdmin, { ...USER, role: 'DOMAIN_ADMIN' as const }, { principal: true, quota: false, remove: true }],
    ['a super admin themselves', superAdmin, { ...USER, userId: 'u1', role: 'SUPER_ADMIN' as const }, { principal: false, quota: true, remove: false }],
  ])('%s', (_, viewer, user, want) => {
    expect(userPermissions(viewer, user)).toEqual(want)
  })
})

describe('parseTargets', () => {
  it('reads one address per line or comma, lowercased, each once', () => {
    expect(parseTargets(' A@example.net\nb@example.net, a@example.net;\n', 'example.net', false)).toEqual({
      targets: ['a@example.net', 'b@example.net'],
    })
  })

  it.each([
    ['', 'Enter at least one address.'],
    ['   \n ', 'Enter at least one address.'],
    ['not-an-address', 'Not an address: not-an-address'],
    ['a@localhost', 'Not an address: a@localhost'],
    ['x@other.example', 'Only a super admin can forward to another domain: x@other.example'],
  ])('refuses %j', (text, error) => {
    expect(parseTargets(text, 'example.net', false)).toEqual({ error })
  })

  it('caps the number of targets as the store does', () => {
    const text = Array.from({ length: 51 }, (_, i) => `u${i}@example.net`).join('\n')

    expect(parseTargets(text, 'example.net', true)).toEqual({ error: 'An alias can forward to at most 50 addresses.' })
  })

  it('lets a super admin forward anywhere', () => {
    expect(parseTargets('x@other.example', 'example.net', true)).toEqual({ targets: ['x@other.example'] })
  })
})

describe('user rule helpers', () => {
  it('reads the part before the last @', () => {
    expect(localOf('first.last@example.net')).toBe('first.last')
    expect(localOf('no-at')).toBe('no-at')
  })

  it('reads only the roles and statuses the API accepts', () => {
    expect(parseRole('DOMAIN_ADMIN')).toBe('DOMAIN_ADMIN')
    expect(parseRole('SUPER_ADMIN')).toBe('USER')
    expect(parseStatus('SUSPENDED')).toBe('SUSPENDED')
    expect(parseStatus('anything')).toBe('ACTIVE')
  })

  it.each([
    [{ status: 'SUSPENDED' as const }, USER, true],
    [{ role: 'USER' as const }, { ...USER, role: 'DOMAIN_ADMIN' as const }, true],
    [{ role: 'DOMAIN_ADMIN' as const }, USER, false],
    [{ status: 'ACTIVE' as const }, USER, false],
    [{ quotaBytes: 1 }, USER, false],
  ])('isDrastic(%o)', (change, user, want) => {
    expect(isDrastic(user, change)).toBe(want)
  })
})
