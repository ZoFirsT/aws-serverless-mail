import type { BadgeProps } from '@fluentui/react-components'
import { ApiError, errorMessage } from '../api/client'
import type { DnsPurpose, DomainStatus, DomainSummary } from './types'

interface StatusLabel {
  readonly text: string
  readonly color: BadgeProps['color']
}

const STATUS: Readonly<Record<DomainStatus, StatusLabel>> = {
  PENDING_DNS: { text: 'Waiting for DNS', color: 'warning' },
  VERIFYING: { text: 'Verifying', color: 'informative' },
  ACTIVE: { text: 'Active', color: 'success' },
  FAILED: { text: 'Failed', color: 'danger' },
  SUSPENDED: { text: 'Suspended', color: 'severe' },
}

/** An unknown status (a newer API) still shows, as itself. */
export function statusLabel(status: string): StatusLabel {
  return Object.hasOwn(STATUS, status) ? STATUS[status as DomainStatus] : { text: status, color: 'subtle' }
}

const PURPOSE: Readonly<Record<DnsPurpose, string>> = {
  inbound: 'Receives mail',
  spf: 'Lets SES send for the bounce domain (SPF)',
  dkim: 'Signs outgoing mail (DKIM)',
  'mail-from': 'Bounce domain (MAIL FROM)',
  dmarc: 'Mail policy (DMARC)',
}

export function purposeLabel(purpose: string): string {
  return Object.hasOwn(PURPOSE, purpose) ? PURPOSE[purpose as DnsPurpose] : purpose
}

export function typeLabel(domain: DomainSummary): string {
  if (domain.aliasOf) {
    return `Alias of ${domain.aliasOf}`
  }
  return domain.type === 'PRIMARY' ? 'Primary' : domain.type
}

const ROLE: Readonly<Record<string, string>> = {
  SUPER_ADMIN: 'Super admin',
  DOMAIN_ADMIN: 'Domain admin',
  USER: 'User',
}

export function roleLabel(role: string): string {
  return Object.hasOwn(ROLE, role) ? (ROLE[role] as string) : role
}

/**
 * The client hides 5xx text, which is right for crashes; these 5xx answers
 * are expected, though, and say what to do next.
 */
const RETRYABLE: Readonly<Record<string, string>> = {
  identity_failed: "SES could not set up the domain's identity. Try again.",
  ses_unavailable: 'SES cannot be reached to check the domain. Try again later.',
  invite_failed: 'The mailbox exists, but its sign-in could not be created. Use Invite to try again.',
  signout_failed: "The user is suspended, but their sessions could not be ended. Save again to finish.",
}

export function adminErrorMessage(error: unknown): string {
  if (error instanceof ApiError && Object.hasOwn(RETRYABLE, error.code)) {
    return RETRYABLE[error.code] as string
  }
  return errorMessage(error)
}
