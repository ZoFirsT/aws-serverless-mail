import type { BadgeProps } from '@fluentui/react-components'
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
