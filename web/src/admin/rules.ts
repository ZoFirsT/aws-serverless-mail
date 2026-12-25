import type { Alias, DirectoryUser, DomainSummary, GrantableRole, UserChange, UserStatus, Viewer } from './types'
import { en, type Messages } from '../i18n/messages'

/**
 * What the viewer may change, as the API decides it: role and status of a
 * mailbox that has a sign-in, is not a super admin's and is not their own;
 * the quota, for super admins only. Such a mailbox can also be removed, with a
 * sign-in or without.
 */
export function userPermissions(viewer: Viewer, user: DirectoryUser): { principal: boolean; quota: boolean; remove: boolean } {
  const remove = user.role !== 'SUPER_ADMIN' && user.userId !== viewer.userId
  return { principal: user.signIn && remove, quota: viewer.isSuperAdmin, remove }
}

/**
 * What on the domain still sends mail to a mailbox: the API refuses to delete it
 * until these point elsewhere. Aliases of other domains only the API knows.
 */
export function mailboxUses(
  email: string,
  domain: DomainSummary,
  aliases: readonly Alias[],
  words: Messages['admin']['users']['remove'] = en.admin.users.remove,
): readonly string[] {
  return [
    ...(domain.catchAll === email ? [words.catchAll(domain.name)] : []),
    ...aliases.filter((alias) => alias.targets.includes(email)).map((alias) => alias.email),
  ]
}

/** The store's cap on one alias's targets. */
const MAX_TARGETS = 50
const ADDRESS = /^[^@\s]+@[^@\s]+\.[^@\s]+$/

type Parsed = { readonly targets: readonly string[] } | { readonly error: string }

/** Addresses one per line (commas work too), lowercased, each once. */
export function parseTargets(text: string, domain: string, isSuperAdmin: boolean, words: Messages['admin'] = en.admin): Parsed {
  const targets = [...new Set(text.split(/[\s,;]+/).map((t) => t.trim().toLowerCase()).filter((t) => t !== ''))]
  if (targets.length === 0) {
    return { error: words.aliases.enterAddress }
  }
  if (targets.length > MAX_TARGETS) {
    return { error: words.aliases.tooManyTargets(MAX_TARGETS) }
  }
  const bad = targets.find((t) => !ADDRESS.test(t))
  if (bad) {
    return { error: words.aliases.notAddress(bad) }
  }
  const outside = targets.find((t) => t.slice(t.lastIndexOf('@') + 1) !== domain)
  if (outside && !isSuperAdmin) {
    return { error: words.aliases.onlySuperAdmin(outside) }
  }
  return { targets }
}

/** The part of an address before its last @. */
export function localOf(email: string): string {
  const at = email.lastIndexOf('@')
  return at < 0 ? email : email.slice(0, at)
}

export function parseRole(value: string): GrantableRole {
  return value === 'DOMAIN_ADMIN' ? 'DOMAIN_ADMIN' : 'USER'
}

export function parseStatus(value: string): UserStatus {
  return value === 'SUSPENDED' ? 'SUSPENDED' : 'ACTIVE'
}

/** Changes that lock someone out or take rights away: the admin confirms them first. */
export function isDrastic(user: DirectoryUser, change: UserChange): boolean {
  return change.status === 'SUSPENDED' || (user.role === 'DOMAIN_ADMIN' && change.role === 'USER')
}
