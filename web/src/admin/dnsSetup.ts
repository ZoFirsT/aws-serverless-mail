import type { BadgeProps } from '@fluentui/react-components'
import { en, type Messages } from '../i18n/messages'
import type { DnsRecord, DnsState, DomainDetail } from './types'

type DnsWords = Messages['admin']['dns']

/** How often a domain being set up is read again, to show what the checker found since. */
const SETTLING_INTERVAL_MS = 30_000
/** How often the platform checks the optional records of every other domain. */
const HOSTS_CHECK_INTERVAL_MS = 5 * 60_000

/**
 * Where a domain is on its way here: `publish` its records; `move` its mail,
 * once it is active; `done`. `repair` is an active domain with records
 * missing, `unchecked` one the checker has not looked at yet, `failed` one
 * that took more than 72 hours.
 */
export type SetupPhase = 'publish' | 'failed' | 'unchecked' | 'repair' | 'move' | 'done'

export interface DnsSetup {
  readonly phase: SetupPhase
  /** Records in place of those that verify the domain: all but the MX record, which comes last. */
  readonly found: number
  readonly total: number
  readonly checkedAt?: string
}

/** The MX record that brings the domain's mail here. */
export function isInbound(record: DnsRecord): boolean {
  return record.purpose === 'inbound'
}

/** Undefined while there is nothing to publish, or nothing to gain from it (a suspended domain). */
export function dnsSetup({ domain, dns }: DomainDetail): DnsSetup | undefined {
  if (!dns || domain.status === 'SUSPENDED') {
    return undefined
  }
  const verify = dns.records.filter((r) => !isInbound(r))
  const found = verify.filter((r) => r.state === 'found').length
  const base = { found, total: verify.length, checkedAt: dns.checkedAt || undefined }
  if (domain.status === 'FAILED') {
    return { ...base, phase: 'failed' }
  }
  if (domain.status !== 'ACTIVE') {
    return { ...base, phase: 'publish' }
  }
  if (!base.checkedAt) {
    return { ...base, phase: 'unchecked' }
  }
  if (found < verify.length) {
    return { ...base, phase: 'repair' }
  }
  return { ...base, phase: dns.records.every((r) => r.state === 'found') ? 'done' : 'move' }
}

/** What to call the step the domain is at. */
export function setupTitle({ phase, found, total, checkedAt }: DnsSetup, { setup }: DnsWords): string {
  if (phase === 'repair' || (phase === 'publish' && checkedAt !== undefined)) {
    return setup.found(found, total)
  }
  return setup.titles[phase]
}

/** How often to read a domain again, since what the platform finds of it may change by itself. */
export function refreshEvery(detail: DomainDetail | undefined): number | false {
  if (isSettling(detail)) {
    return SETTLING_INTERVAL_MS
  }
  return detail?.hosts ? HOSTS_CHECK_INTERVAL_MS : false
}

/** Whether the domain is on its way to a state it stays in. */
export function isSettling(detail: DomainDetail | undefined): boolean {
  const phase = detail && dnsSetup(detail)?.phase
  return (phase !== undefined && phase !== 'done' && phase !== 'failed') || detail?.hosts?.status === 'issuing'
}

export interface StateLabel {
  readonly text: string
  readonly color: BadgeProps['color']
  /** How to mend it. */
  readonly hint?: string
}

const STATE_COLORS: Readonly<Record<DnsState, BadgeProps['color']>> = {
  found: 'success',
  waiting: 'informative',
  missing: 'warning',
  different: 'danger',
  duplicate: 'danger',
}

function isSpf(record: DnsRecord): boolean {
  return record.type === 'TXT' && (record.purpose === 'spf' || record.purpose === 'mail-from')
}

function hintOf(record: DnsRecord, state: DnsState, { hints }: DnsWords): string | undefined {
  switch (state) {
    case 'found':
      return undefined
    case 'waiting':
      return hints.waiting
    case 'missing':
      return record.type === 'CNAME' ? hints.proxied : undefined
    case 'different':
      return isSpf(record) ? hints.spfWithoutSes : hints.different
    case 'duplicate':
      return isSpf(record) ? hints.spfTwice : hints.duplicate
  }
}

/** What to show of a record's state; one this app does not know (a newer API) shows as itself. */
export function stateLabel(record: DnsRecord, words: DnsWords = en.admin.dns): StateLabel {
  const { state } = record
  if (state === undefined) {
    return { text: words.states.unchecked, color: 'subtle' }
  }
  if (!Object.hasOwn(STATE_COLORS, state)) {
    return { text: state, color: 'subtle' }
  }
  if (isInbound(record) && (state === 'different' || state === 'duplicate')) {
    // Mail that still goes to another service is a step to take, not a mistake.
    return state === 'different'
      ? { text: words.states.elsewhere, color: 'warning' }
      : { text: words.states.alsoElsewhere, color: 'warning', hint: words.hints.alsoElsewhere }
  }
  return { text: words.states[state], color: STATE_COLORS[state], hint: hintOf(record, state, words) }
}
