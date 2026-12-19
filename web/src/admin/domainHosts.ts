import type { BadgeProps } from '@fluentui/react-components'
import { en, type Messages } from '../i18n/messages'
import { isInbound } from './dnsSetup'
import type { DnsRecord, DomainDetail, HostsStatus } from './types'

/**
 * When to publish the records about TLS: `later`, once the policy they point
 * to is served, and `needMx` while some of the domain's mail goes elsewhere,
 * which the policy would stop.
 */
export type PublishPolicies = 'now' | 'later' | 'needMx'

export interface HostsSetup {
  /** The names that point to the platform. */
  readonly addresses: readonly DnsRecord[]
  readonly policies: readonly DnsRecord[]
  /** The domain's own address of the webmail, once it works. */
  readonly webmail?: string
  readonly publishPolicies: PublishPolicies
}

/** Undefined for a domain that has no optional records. */
export function hostsSetup({ dns, hosts }: DomainDetail): HostsSetup | undefined {
  if (!hosts) {
    return undefined
  }
  const addresses = hosts.records.filter((r) => r.type === 'CNAME')
  const served = hosts.status === 'ready' ? addresses.filter((r) => r.state === 'found') : []
  const mailIsHere = dns?.records.filter(isInbound).every((r) => r.state === 'found') ?? false
  const policyWorks = served.some((r) => r.purpose === 'mta-sts')
  return {
    addresses,
    policies: hosts.records.filter((r) => r.type !== 'CNAME'),
    webmail: served.find((r) => r.purpose === 'webmail')?.name,
    publishPolicies: mailIsHere ? (policyWorks ? 'now' : 'later') : 'needMx',
  }
}

export interface HostsStatusLabel {
  readonly text: string
  readonly color: BadgeProps['color']
  readonly body: string
}

const STATUS_COLORS: Readonly<Record<HostsStatus, BadgeProps['color']>> = {
  waiting: 'subtle',
  issuing: 'informative',
  ready: 'success',
  refused: 'danger',
  taken: 'danger',
  full: 'warning',
}

/** A status this app does not know (a newer API) shows as itself. */
export function hostsStatusLabel(status: HostsStatus, words: Messages['admin']['hosts'] = en.admin.hosts): HostsStatusLabel {
  return Object.hasOwn(STATUS_COLORS, status)
    ? { text: words.statuses[status], color: STATUS_COLORS[status], body: words.bodies[status] }
    : { text: status, color: 'subtle', body: '' }
}
