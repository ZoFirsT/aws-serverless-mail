import { type QueryClient, useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useApi } from '../api/ApiContext'
import { localOf } from './rules'
import type { Alias, AuditEntry, DirectoryUser, GrantableRole, NewUser, UserChange, UserWithPassword } from './types'

const PAGE_SIZE = '50'

export interface Page<T> {
  readonly items: readonly T[]
  readonly nextCursor?: string
}

function domainPath(domain: string): string {
  return `/api/admin/domains/${encodeURIComponent(domain)}`
}

function usersKey(domain: string) {
  return ['admin', 'users', domain] as const
}

function aliasesKey(domain: string) {
  return ['admin', 'aliases', domain] as const
}

function auditKey(domain: string) {
  return ['admin', 'audit', domain] as const
}

/** A change shows in its list and adds an audit entry; a failed one may have done part of it. */
function refresh(client: QueryClient, ...keys: readonly (readonly string[])[]): void {
  for (const queryKey of keys) {
    void client.invalidateQueries({ queryKey })
  }
}

/** Pages of 50 for lists that may grow: users and the audit log. */
function usePaged<T>(key: readonly string[], path: string) {
  const api = useApi()
  return useInfiniteQuery({
    queryKey: key,
    initialPageParam: undefined as string | undefined,
    refetchOnWindowFocus: false,
    queryFn: async ({ pageParam, signal }): Promise<Page<T>> => {
      const query = new URLSearchParams({ limit: PAGE_SIZE })
      if (pageParam) {
        query.set('cursor', pageParam)
      }
      const { data, meta } = await api.get<T[]>(`${path}?${query}`, signal)
      return { items: data, nextCursor: typeof meta.nextCursor === 'string' ? meta.nextCursor : undefined }
    },
    getNextPageParam: (page) => page.nextCursor,
  })
}

export function useUsers(domain: string) {
  return usePaged<DirectoryUser>(usersKey(domain), `${domainPath(domain)}/users`)
}

export function useAudit(domain: string) {
  return usePaged<AuditEntry>(auditKey(domain), `${domainPath(domain)}/audit`)
}

export function useAliases(domain: string) {
  const api = useApi()
  return useQuery({
    queryKey: aliasesKey(domain),
    queryFn: async ({ signal }) => (await api.get<Alias[]>(`${domainPath(domain)}/aliases`, signal)).data,
  })
}

/** Creates a mailbox and invites it; a failed invite leaves the mailbox, so the list refreshes either way. */
export function useCreateUser(domain: string) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async (user: NewUser) => (await api.send<UserWithPassword>('POST', `${domainPath(domain)}/users`, user)).data,
    gcTime: 0,
    onSettled: () => refresh(client, usersKey(domain), auditKey(domain)),
  })
}

export function useInviteUser(domain: string) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async ({ local, role }: { local: string; role: GrantableRole }) =>
      (await api.send<UserWithPassword>('POST', `${domainPath(domain)}/users/${encodeURIComponent(local)}/invite`, { role })).data,
    gcTime: 0,
    onSettled: () => refresh(client, usersKey(domain), auditKey(domain)),
  })
}

/** Gives a user a new temporary password and signs them out everywhere. */
export function useResetPassword(domain: string) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async (local: string) =>
      (await api.send<UserWithPassword>('POST', `${domainPath(domain)}/users/${encodeURIComponent(local)}/password-reset`, {})).data,
    // The password must not outlive the dialog that shows it.
    gcTime: 0,
    onSettled: () => refresh(client, auditKey(domain)),
  })
}

/** Removes a user's authenticator app, so the next sign-in sets up a new one. */
export function useResetTotp(domain: string) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async (local: string) => {
      await api.send<DirectoryUser>('POST', `${domainPath(domain)}/users/${encodeURIComponent(local)}/totp-reset`, {})
    },
    onSettled: () => refresh(client, auditKey(domain)),
  })
}

export function useUpdateUser(domain: string) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async ({ local, change }: { local: string; change: UserChange }) =>
      (await api.send<DirectoryUser>('PATCH', `${domainPath(domain)}/users/${encodeURIComponent(local)}`, change)).data,
    onSettled: () => refresh(client, usersKey(domain), auditKey(domain)),
  })
}

/**
 * Deletes a mailbox for good. It stays pending until the list is read again, so
 * that the row is gone by the time the dialog closes.
 */
export function useDeleteUser(domain: string) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    // The ID as well: the address is free at once, and may be another mailbox's when this is sent again.
    mutationFn: async ({ email, userId }: DirectoryUser) => {
      await api.send<void>('DELETE', `${domainPath(domain)}/users/${encodeURIComponent(localOf(email))}?userId=${encodeURIComponent(userId)}`)
    },
    onSettled: () => {
      refresh(client, auditKey(domain))
      return client.invalidateQueries({ queryKey: usersKey(domain) })
    },
  })
}

export function usePutAlias(domain: string) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async ({ local, targets }: { local: string; targets: readonly string[] }) =>
      (await api.send<Alias>('PUT', `${domainPath(domain)}/aliases/${encodeURIComponent(local)}`, { targets })).data,
    onSettled: () => refresh(client, aliasesKey(domain), auditKey(domain)),
  })
}

export function useDeleteAlias(domain: string) {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async (local: string) => {
      await api.send<void>('DELETE', `${domainPath(domain)}/aliases/${encodeURIComponent(local)}`)
    },
    onSettled: () => refresh(client, aliasesKey(domain), auditKey(domain)),
  })
}
