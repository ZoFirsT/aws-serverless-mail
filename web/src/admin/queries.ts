import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import { useApi } from '../api/ApiContext'
import type { ApiResult } from '../api/client'
import type { DomainChange, DomainDetail, DomainDns, DomainSummary } from './types'

interface DomainWire {
  readonly domain: DomainSummary
  readonly dns: DomainDns | null
}

const DOMAINS_KEY = ['admin', 'domains'] as const

function domainKey(name: string) {
  return ['admin', 'domain', name] as const
}

function domainPath(name: string): string {
  return `/api/admin/domains/${encodeURIComponent(name)}`
}

function toDetail({ data, meta }: ApiResult<DomainWire>): DomainDetail {
  return { domain: data.domain, dns: data.dns ?? null, dnsPending: meta.dnsPending === true }
}

/** Every write answers with the domain as it now is: show that, and refresh the list. */
function remember(client: QueryClient, detail: DomainDetail): void {
  client.setQueryData(domainKey(detail.domain.name), detail)
  void client.invalidateQueries({ queryKey: DOMAINS_KEY })
}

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

/** Sets up the domain's SES identity again, after an attempt that did not finish. */
export function useProvisionDomain(name: string) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async () => toDetail(await api.send<DomainWire>('POST', `${domainPath(name)}/identity`, {})),
    onSuccess: (detail) => remember(client, detail),
  })
}
