import { describe, expect, it } from 'vitest'
import { dnsSetup, isSettling, stateLabel } from './dnsSetup'
import type { DnsRecord, DnsState, DomainDetail, DomainStatus } from './types'

function record(purpose: DnsRecord['purpose'], state?: DnsState): DnsRecord {
  return { type: 'TXT', name: `${purpose}.example.net`, value: 'v', purpose, state }
}

function detail(status: DomainStatus, states: { readonly mx?: DnsState; readonly spf?: DnsState; readonly checkedAt?: string }): DomainDetail {
  const records = [record('inbound', states.mx), record('spf', states.spf), record('dmarc', 'found')]
  return {
    domain: { name: 'example.net', status, type: 'PRIMARY' },
    dns: { records, bind: '', checkedAt: states.checkedAt ?? '2026-12-19T09:30:00Z' },
    hosts: null,
    dnsPending: false,
  }
}

describe('dnsSetup', () => {
  it.each([
    ['PENDING_DNS', 'missing', 'missing', 'publish'],
    ['VERIFYING', 'found', 'duplicate', 'publish'],
    ['FAILED', 'missing', 'missing', 'failed'],
    ['ACTIVE', 'different', 'found', 'move'],
    ['ACTIVE', 'duplicate', 'found', 'move'],
    ['ACTIVE', 'different', 'missing', 'repair'],
    ['ACTIVE', 'found', 'found', 'done'],
  ] as const)('a %s domain with MX %s and SPF %s is at "%s"', (status, mx, spf, phase) => {
    expect(dnsSetup(detail(status, { mx, spf }))?.phase).toBe(phase)
  })

  it('counts the records found, the MX record aside', () => {
    expect(dnsSetup(detail('VERIFYING', { mx: 'found', spf: 'missing' }))).toMatchObject({ found: 1, total: 2 })
  })

  it('says nothing about a suspended domain, or one without records', () => {
    expect(dnsSetup(detail('SUSPENDED', {}))).toBeUndefined()
    expect(dnsSetup({ ...detail('VERIFYING', {}), dns: null })).toBeUndefined()
  })

  it('knows an active domain that was never checked', () => {
    expect(dnsSetup(detail('ACTIVE', { checkedAt: '' }))?.phase).toBe('unchecked')
  })

  it('follows a domain only while something can still change by itself', () => {
    expect(isSettling(detail('VERIFYING', {}))).toBe(true)
    expect(isSettling(detail('ACTIVE', { mx: 'different', spf: 'found' }))).toBe(true)
    expect(isSettling(detail('ACTIVE', { mx: 'found', spf: 'found' }))).toBe(false)
    expect(isSettling(detail('FAILED', {}))).toBe(false)
    expect(isSettling(undefined)).toBe(false)
  })
})

describe('stateLabel', () => {
  it('tells how to mend an SPF record the domain already has', () => {
    expect(stateLabel(record('spf', 'different')).hint).toMatch(/Add include:amazonses\.com to it/)
    expect(stateLabel(record('spf', 'duplicate')).hint).toMatch(/Merge them into one/)
  })

  it('treats the SPF record of the bounce domain alike, but not its MX record', () => {
    expect(stateLabel(record('mail-from', 'different')).hint).toMatch(/Add include:amazonses\.com/)
    expect(stateLabel({ ...record('mail-from', 'different'), type: 'MX' }).hint).toMatch(/Replace it/)
  })

  it('does not call mail that goes to another service a mistake', () => {
    expect(stateLabel(record('inbound', 'different'))).toMatchObject({ text: 'Points elsewhere', color: 'warning' })
  })

  it('shows a state it does not know, from a newer API, as itself', () => {
    expect(stateLabel(record('spf', 'odd' as DnsState))).toEqual({ text: 'odd', color: 'subtle' })
    expect(stateLabel(record('spf'))).toEqual({ text: 'Not checked', color: 'subtle' })
  })
})
