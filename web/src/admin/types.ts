/** Shapes of the admin API (backend/internal/api/admin*.go); see docs/architecture.md section 9. */
export type Role = 'SUPER_ADMIN' | 'DOMAIN_ADMIN' | 'USER'

export type DomainStatus = 'PENDING_DNS' | 'VERIFYING' | 'ACTIVE' | 'FAILED' | 'SUSPENDED'

export interface DomainSummary {
  readonly name: string
  readonly status: DomainStatus
  readonly type: string
  readonly aliasOf?: string
  readonly catchAll?: string
  /** The domain receives mail but may not send: too much of its mail bounced or was reported as spam. */
  readonly sendingPaused?: boolean
}

export type DnsPurpose = 'inbound' | 'spf' | 'dkim' | 'mail-from' | 'dmarc' | 'webmail' | 'mta-sts' | 'tls-reports'

/**
 * What the last check found where a record should be: `waiting` is published
 * but not yet seen by SES, `different` another value, `duplicate` more
 * records than there may be.
 */
export type DnsState = 'found' | 'waiting' | 'missing' | 'different' | 'duplicate'

export interface DnsRecord {
  readonly type: string
  readonly name: string
  readonly value: string
  readonly priority?: number
  readonly purpose: DnsPurpose
  /** Absent until the record is checked. */
  readonly state?: DnsState
}

export interface DomainDns {
  readonly records: readonly DnsRecord[]
  readonly bind: string
  readonly checkedAt?: string
}

/**
 * How far the domain's own web names are: `waiting` for them to point here,
 * `issuing` their certificate, `refused` one until `retryAt`, `taken` by
 * another CloudFront service, `full` when the platform has no room for more.
 */
export type HostsStatus = 'waiting' | 'issuing' | 'ready' | 'refused' | 'taken' | 'full'

/** The optional records: the domain's own web names, and TLS for its mail. */
export interface DomainHosts {
  readonly records: readonly DnsRecord[]
  readonly status: HostsStatus
  readonly checkedAt?: string
  /** Whether all of the domain's mail came here at the last check. */
  readonly mailHere: boolean
  readonly retryAt?: string
}

/**
 * A domain and the DNS records it must publish; `dns` is null until SES gives
 * it DKIM tokens, `hosts` unless the domain is active.
 */
export interface DomainDetail {
  readonly domain: DomainSummary
  readonly dns: DomainDns | null
  readonly hosts: DomainHosts | null
  readonly dnsPending: boolean
}

/**
 * What a PATCH may change: a status or the domain an alias domain points to
 * ("" makes it primary), both super admins only, or the catch-all ("" removes it).
 */
export interface DomainChange {
  /** VERIFYING checks a FAILED domain again (#16). */
  readonly status?: 'ACTIVE' | 'SUSPENDED' | 'VERIFYING'
  readonly catchAll?: string
  readonly aliasOf?: string
  /** Super admins only. */
  readonly sendingPaused?: boolean
}

export type AdminRole = Exclude<Role, 'USER'>

export function isAdmin(role: string | undefined): role is AdminRole {
  return role === 'SUPER_ADMIN' || role === 'DOMAIN_ADMIN'
}

/** The roles the API may grant; SUPER_ADMIN is the operator's (mailctl). */
export type GrantableRole = 'USER' | 'DOMAIN_ADMIN'

export type UserStatus = 'ACTIVE' | 'SUSPENDED'

/** A mailbox; role and status exist once it has a sign-in. */
export interface DirectoryUser {
  readonly userId: string
  readonly email: string
  readonly role?: Role
  readonly status?: UserStatus
  readonly quotaBytes: number
  readonly usedBytes: number
  readonly signIn: boolean
}

/** The answer that creates or resets a password; the password is never sent again. */
export interface UserWithPassword extends DirectoryUser {
  readonly temporaryPassword: string
}

export interface NewUser {
  readonly local: string
  readonly role: GrantableRole
  /** Super admins only; without it the mailbox gets the default (5 GiB). */
  readonly quotaBytes?: number
}

export interface UserChange {
  readonly role?: GrantableRole
  readonly status?: UserStatus
  readonly quotaBytes?: number
}

export interface Alias {
  readonly email: string
  readonly targets: readonly string[]
}

/** One audited change; byPlatform hides who, for a domain admin, when the platform made it. */
export interface AuditEntry {
  readonly at: string
  readonly actorId?: string
  readonly actorEmail?: string
  readonly byPlatform?: boolean
  readonly action: string
  readonly target: string
  readonly detail?: readonly string[]
}

/** Who is looking: their own row and the super-admin-only controls depend on it. */
export interface Viewer {
  readonly userId: string
  readonly isSuperAdmin: boolean
}
