import { describe, expect, it } from 'vitest'
import { parseTargets, userPermissions } from './rules'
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
    ['a user, by a domain admin', domainAdmin, USER, { principal: true, quota: false }],
    ['a user, by a super admin', superAdmin, USER, { principal: true, quota: true }],
    ['themselves', domainAdmin, { ...USER, userId: 'u1' }, { principal: false, quota: false }],
    ['a super admin, by a super admin', superAdmin, { ...USER, role: 'SUPER_ADMIN' as const }, { principal: false, quota: true }],
    ['a mailbox with no sign-in', domainAdmin, { ...USER, signIn: false, role: undefined }, { principal: false, quota: false }],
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
