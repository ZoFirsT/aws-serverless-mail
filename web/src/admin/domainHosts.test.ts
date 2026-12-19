import { describe, expect, it } from 'vitest'
import { hostsSetup, hostsStatusLabel } from './domainHosts'
import { refreshEvery } from './dnsSetup'
import type { DnsState, DomainDetail, DomainHosts, HostsStatus } from './types'

interface Given {
  readonly status?: HostsStatus
  readonly webmail?: DnsState
  readonly mtaSts?: DnsState
  readonly mailHere?: boolean
  readonly policy?: DnsState
}

function detail({ status = 'ready', webmail = 'found', mtaSts = 'found', mailHere = true, policy }: Given, changes: Partial<DomainHosts> = {}): DomainDetail {
  return {
    domain: { name: 'example.net', status: 'ACTIVE', type: 'PRIMARY' },
    dns: {
      records: [{ type: 'MX', name: 'example.net', value: 'inbound-smtp.example', priority: 10, purpose: 'inbound', state: 'found' }],
      bind: '',
      checkedAt: '2026-12-20T09:00:00Z',
    },
    hosts: {
      status,
      mailHere,
      records: [
        { type: 'CNAME', name: 'mail.example.net', value: 'd1.cloudfront.net', purpose: 'webmail', state: webmail },
        { type: 'CNAME', name: 'mta-sts.example.net', value: 'd1.cloudfront.net', purpose: 'mta-sts', state: mtaSts },
        { type: 'TXT', name: '_mta-sts.example.net', value: 'v=STSv1; id=1', purpose: 'mta-sts', state: policy },
        { type: 'TXT', name: '_smtp._tls.example.net', value: 'v=TLSRPTv1; rua=mailto:dmarc@example.net', purpose: 'tls-reports' },
      ],
      ...changes,
    },
    dnsPending: false,
  }
}

describe('hostsSetup', () => {
  it('has nothing to say of a domain without optional records', () => {
    expect(hostsSetup({ ...detail({}), hosts: null })).toBeUndefined()
  })

  it('keeps the addresses apart from the policies, which come after them', () => {
    const setup = hostsSetup(detail({}))

    expect(setup?.addresses.map((r) => r.name)).toEqual(['mail.example.net', 'mta-sts.example.net'])
    expect(setup?.policies.map((r) => r.name)).toEqual(['_mta-sts.example.net', '_smtp._tls.example.net'])
  })

  it.each([
    ['both work', {}, 'mail.example.net', 'now'],
    ['the certificate is on its way', { status: 'issuing' }, undefined, 'later'],
    ['only the webmail has its name', { mtaSts: 'missing' }, 'mail.example.net', 'later'],
    ['only the policy has its name', { webmail: 'missing' }, undefined, 'now'],
    ['some mail still goes elsewhere', { mailHere: false, policy: 'missing' }, 'mail.example.net', 'needMx'],
    ['the mail left and the policy did not', { mailHere: false, policy: 'found' }, 'mail.example.net', 'remove'],
    ['the mail has not moved, and nothing is set up', { status: 'waiting', webmail: 'missing', mtaSts: 'missing', mailHere: false }, undefined, 'needMx'],
  ] satisfies [string, Given, string | undefined, string][])('when %s', (_, given, webmail, when) => {
    const setup = hostsSetup(detail(given))

    expect(setup?.webmail).toBe(webmail)
    expect(setup?.publishPolicies).toBe(when)
  })

  it('goes without the webmail address of the domain that the webmail itself is at', () => {
    const all = detail({})
    const records = all.hosts?.records.filter((r) => r.purpose !== 'webmail') ?? []

    expect(hostsSetup(detail({}, { records }))?.webmail).toBeUndefined()
  })
})

it('looks again by itself: soon while a certificate is on its way, otherwise as often as the platform checks', () => {
  expect(refreshEvery(detail({ status: 'issuing' }))).toBe(30_000)
  for (const status of ['waiting', 'ready', 'refused', 'taken', 'full'] as const) {
    expect(refreshEvery(detail({ status }))).toBe(300_000)
  }
  expect(refreshEvery({ ...detail({}), hosts: null })).toBe(false)
  expect(refreshEvery(undefined)).toBe(false)
})

it('shows a status it does not know as itself', () => {
  expect(hostsStatusLabel('ready').color).toBe('success')
  expect(hostsStatusLabel('paused' as HostsStatus)).toEqual({ text: 'paused', color: 'subtle', body: '' })
})
