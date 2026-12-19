import type { BadgeProps } from '@fluentui/react-components'
import { ApiError, errorMessage } from '../api/client'
import type { DnsPurpose, DomainStatus, DomainSummary } from './types'
import { en, type Messages } from '../i18n/messages'

type AdminWords = Messages['admin']

interface StatusLabel {
  readonly text: string
  readonly color: BadgeProps['color']
}

const STATUS_COLORS: Readonly<Record<DomainStatus, BadgeProps['color']>> = {
  PENDING_DNS: 'warning',
  VERIFYING: 'informative',
  ACTIVE: 'success',
  FAILED: 'danger',
  SUSPENDED: 'severe',
}

/** An unknown status (a newer API) still shows, as itself. */
export function statusLabel(status: string, words: AdminWords = en.admin): StatusLabel {
  return Object.hasOwn(STATUS_COLORS, status)
    ? { text: words.statuses[status as DomainStatus], color: STATUS_COLORS[status as DomainStatus] }
    : { text: status, color: 'subtle' }
}

/** A domain's status; an active one whose sending is paused says so. */
export function domainStatusLabel(domain: DomainSummary, words: AdminWords = en.admin): StatusLabel {
  return domain.status === 'ACTIVE' && domain.sendingPaused
    ? { text: words.sendingPaused.label, color: 'severe' }
    : statusLabel(domain.status, words)
}

export function purposeLabel(purpose: string, words: AdminWords = en.admin): string {
  return Object.hasOwn(words.purposes, purpose) ? words.purposes[purpose as DnsPurpose] : purpose
}

export function typeLabel(domain: DomainSummary, words: AdminWords = en.admin): string {
  if (domain.aliasOf) {
    return words.aliasOf(domain.aliasOf)
  }
  return domain.type === 'PRIMARY' ? words.primary : domain.type
}

export function roleLabel(role: string, words: AdminWords = en.admin): string {
  const roles: Readonly<Record<string, string>> = words.roles
  return Object.hasOwn(roles, role) ? (roles[role] as string) : role
}

/**
 * The client hides 5xx text, which is right for crashes; these 5xx answers
 * are expected, though, and say what to do next.
 */
export function adminErrorMessage(error: unknown, words: AdminWords = en.admin): string {
  const known: Readonly<Record<string, string>> = { ...words.retryable, ...words.refused }
  if (error instanceof ApiError && Object.hasOwn(known, error.code)) {
    return known[error.code] as string
  }
  return errorMessage(error)
}
