import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import { useApi } from '../api/ApiContext'
import type { ApiResult } from '../api/client'
import { isSettling } from './dnsSetup'
import type { DomainChange, DomainDetail, DomainDns, DomainHosts, DomainSummary } from './types'

interface DomainWire {
  readonly domain: DomainSummary
  readonly dns: DomainDns | null
  /** Absent from an older API. */
  readonly hosts?: DomainHosts | null
}

const DOMAINS_KEY = ['admin', 'domains'] as const

function domainKey(name: string) {
  return ['admin', 'domain', name] as const
}

function domainPath(name: string): string {
  return `/api/admin/domains/${encodeURIComponent(name)}`
}

function toDetail({ data, meta }: ApiResult<DomainWire>): DomainDetail {
  return { domain: data.domain, dns: data.dns ?? null, hosts: data.hosts ?? null, dnsPending: meta.dnsPending === true }
}

/**
 * Every write answers with the domain as it now is: show that, and refresh
 * the list. A read still on its way may be older than the write, so it is
 * dropped first.
 */
async function remember(client: QueryClient, detail: DomainDetail): Promise<void> {
  const queryKey = domainKey(detail.domain.name)
  await client.cancelQueries({ queryKey })
  client.setQueryData(queryKey, detail)
  void client.invalidateQueries({ queryKey: DOMAINS_KEY })
}

/** How often a domain being set up is read again, to show what the checker found since. */
const SETTLING_INTERVAL_MS = 30_000

export function useDomains() {
  const api = useApi()
  return useQuery({
    queryKey: DOMAINS_KEY,
    queryFn: async ({ signal }) => (await api.get<DomainSummary[]>('/api/admin/domains', signal)).data,
  })
}

export function useDomain(name: string) {
  const api = useApi()
  return useQuery({
    queryKey: domainKey(name),
    queryFn: async ({ signal }) => toDetail(await api.get<DomainWire>(domainPath(name), signal)),
    refetchInterval: (query) => (isSettling(query.state.data) ? SETTLING_INTERVAL_MS : false),
  })
}

/** Adds a domain (super admins): SES sets up its identity, and the answer has its DNS records. */
export function useCreateDomain() {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async (name: string) => toDetail(await api.send<DomainWire>('POST', '/api/admin/domains', { name })),
    onSuccess: (detail) => remember(client, detail),
  })
}

export function useUpdateDomain(name: string) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async (change: DomainChange) => toDetail(await api.send<DomainWire>('PATCH', domainPath(name), change)),
    onSuccess: (detail) => remember(client, detail),
  })
}

/** Deletes an empty domain (super admins). `onDeleted` leaves its page first, so nothing asks for it again. */
export function useDeleteDomain(name: string, onDeleted: () => void) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: () => api.send<undefined>('DELETE', domainPath(name)),
    onSuccess: () => {
      client.setQueryData<DomainSummary[]>(DOMAINS_KEY, (domains) => domains?.filter((d) => d.name !== name))
      void client.invalidateQueries({ queryKey: DOMAINS_KEY })
      onDeleted()
      client.removeQueries({ queryKey: domainKey(name) })
    },
  })
}

/** Sets up the domain's SES identity again, after an attempt that did not finish. */
export function useProvisionDomain(name: string) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async () => toDetail(await api.send<DomainWire>('POST', `${domainPath(name)}/identity`, {})),
    onSuccess: (detail) => remember(client, detail),
  })
}

/** Looks the domain's DNS records up now, not at the checker's next round. */
export function useCheckDomain(name: string) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async () => toDetail(await api.send<DomainWire>('POST', `${domainPath(name)}/check`, {})),
    onSuccess: (detail) => remember(client, detail),
  })
}
