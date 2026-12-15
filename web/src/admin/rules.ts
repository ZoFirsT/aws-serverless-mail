import type { DirectoryUser, Viewer } from './types'

/**
 * What the viewer may change, as the API decides it: role and status of a
 * mailbox that has a sign-in, is not a super admin's and is not their own;
 * the quota, for super admins only.
 */
export function userPermissions(viewer: Viewer, user: DirectoryUser): { principal: boolean; quota: boolean } {
  const principal = user.signIn && user.role !== 'SUPER_ADMIN' && user.userId !== viewer.userId
  return { principal, quota: viewer.isSuperAdmin }
}

/** The store's cap on one alias's targets. */
const MAX_TARGETS = 50
const ADDRESS = /^[^@\s]+@[^@\s]+\.[^@\s]+$/

type Parsed = { readonly targets: readonly string[] } | { readonly error: string }

/** Addresses one per line (commas work too), lowercased, each once. */
export function parseTargets(text: string, domain: string, isSuperAdmin: boolean): Parsed {
  const targets = [...new Set(text.split(/[\s,;]+/).map((t) => t.trim().toLowerCase()).filter((t) => t !== ''))]
  if (targets.length === 0) {
    return { error: 'Enter at least one address.' }
  }
  if (targets.length > MAX_TARGETS) {
    return { error: `An alias can forward to at most ${MAX_TARGETS} addresses.` }
  }
  const bad = targets.find((t) => !ADDRESS.test(t))
  if (bad) {
    return { error: `Not an address: ${bad}` }
  }
  const outside = targets.find((t) => t.slice(t.lastIndexOf('@') + 1) !== domain)
  if (outside && !isSuperAdmin) {
    return { error: `Only a super admin can forward to another domain: ${outside}` }
  }
  return { targets }
}
