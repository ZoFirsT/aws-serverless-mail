/** Shapes of the admin API (backend/internal/api/admin*.go); see docs/architecture.md section 9. */
export type Role = 'SUPER_ADMIN' | 'DOMAIN_ADMIN' | 'USER'

export type DomainStatus = 'PENDING_DNS' | 'VERIFYING' | 'ACTIVE' | 'FAILED' | 'SUSPENDED'

export interface DomainSummary {
  readonly name: string
  readonly status: DomainStatus
  readonly type: string
  readonly aliasOf?: string
  readonly catchAll?: string
}

export type DnsPurpose = 'inbound' | 'spf' | 'dkim' | 'mail-from' | 'dmarc'

export interface DnsRecord {
  readonly type: string
  readonly name: string
  readonly value: string
  readonly priority?: number
  readonly purpose: DnsPurpose
}

export interface DomainDns {
  readonly records: readonly DnsRecord[]
  readonly bind: string
}

/** A domain and the DNS records it must publish; `dns` is null until SES gives it DKIM tokens. */
export interface DomainDetail {
  readonly domain: DomainSummary
  readonly dns: DomainDns | null
  readonly dnsPending: boolean
}

/** What a PATCH may change: a status (super admins) or the catch-all ("" removes it). */
export interface DomainChange {
  readonly status?: 'ACTIVE' | 'SUSPENDED'
  readonly catchAll?: string
}

export type AdminRole = Exclude<Role, 'USER'>

export function isAdmin(role: string | undefined): role is AdminRole {
  return role === 'SUPER_ADMIN' || role === 'DOMAIN_ADMIN'
}
