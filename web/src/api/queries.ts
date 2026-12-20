import { keepPreviousData, useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { useApi } from './ApiContext'
import type { Attachment, ConfirmedAddress, Folder, Forwarding, Identity, Me, MessageBody, MessageDetail, MessageSummary, Notifications, Signature, Vacation } from './types'

const PAGE_SIZE = '50'
const SEARCH_STALE_MS = 5 * 60 * 1000
/** The API runs few requests at a time; a message full of images must not take them all. */
const IMAGES_AT_ONCE = 2

export interface MessagePage {
  readonly messages: readonly MessageSummary[]
  readonly nextCursor?: string
}

function folderPath(folder: string): string {
  return encodeURIComponent(folder)
}

export function useMe() {
  const api = useApi()
  return useQuery({ queryKey: ['me'], queryFn: async ({ signal }) => (await api.get<Me>('/api/me', signal)).data })
}

export const IDENTITIES_KEY = ['identities'] as const

/**
 * The addresses I may send as, with my sender name: my mailbox first, then
 * aliases that forward to it. Saving the name updates this query (SenderNamePanel).
 */
export function useIdentities() {
  const api = useApi()
  return useQuery({
    queryKey: IDENTITIES_KEY,
    // Aliases change rarely; a new one shows on the next sign-in or refetch.
    staleTime: 5 * 60 * 1000,
    queryFn: async ({ signal }) => (await api.get<Identity[]>('/api/identities', signal)).data,
  })
}

/** Every address I may send as; just the mailbox until (or unless) the list loads. */
export function useMyAddresses(): readonly string[] {
  const me = useMe()
  const identities = useIdentities()
  return me.data ? [me.data.email, ...(identities.data?.map((i) => i.address) ?? [])] : []
}

export const SIGNATURE_KEY = ['signature'] as const

/** My signature; saving it updates this query (SignaturePanel). */
export function useSignature() {
  const api = useApi()
  return useQuery({
    queryKey: SIGNATURE_KEY,
    staleTime: 5 * 60 * 1000,
    queryFn: async ({ signal }) => (await api.get<Signature>('/api/settings/signature', signal)).data,
  })
}

export const FORWARDING_KEY = ['forwarding'] as const
export const FORWARDING_PATH = '/api/settings/forwarding'

/** Where my mail is forwarded; the ForwardingPanel's actions update this query. */
export function useForwarding() {
  const api = useApi()
  return useQuery({
    queryKey: FORWARDING_KEY,
    queryFn: async ({ signal }) => (await api.get<Forwarding>(FORWARDING_PATH, signal)).data,
  })
}

export const RECOVERY_KEY = ['recovery'] as const
export const RECOVERY_PATH = '/api/settings/recovery'

/** Where a code for a forgotten password goes; the RecoveryPanel's actions update this query. */
export function useRecovery() {
  const api = useApi()
  return useQuery({
    queryKey: RECOVERY_KEY,
    queryFn: async ({ signal }) => (await api.get<ConfirmedAddress>(RECOVERY_PATH, signal)).data,
  })
}

export const VACATION_KEY = ['vacation'] as const

/** My automatic reply; saving it updates this query (VacationPanel). */
export function useVacation() {
  const api = useApi()
  return useQuery({
    queryKey: VACATION_KEY,
    staleTime: 5 * 60 * 1000,
    queryFn: async ({ signal }) => (await api.get<Vacation>('/api/settings/vacation', signal)).data,
  })
}

export const NOTIFICATIONS_KEY = ['notifications'] as const
export const NOTIFICATIONS_PATH = '/api/settings/notifications'
export const DEVICES_PATH = `${NOTIFICATIONS_PATH}/devices`

/** How I am told of new mail; the NotificationsPanel's actions update this query. */
export function useNotifications() {
  const api = useApi()
  return useQuery({
    queryKey: NOTIFICATIONS_KEY,
    staleTime: 0,
    queryFn: async ({ signal }) => (await api.get<Notifications>(NOTIFICATIONS_PATH, signal)).data,
  })
}

export function useFolders() {
  const api = useApi()
  return useQuery({ queryKey: ['folders'], queryFn: async ({ signal }) => (await api.get<Folder[]>('/api/folders', signal)).data })
}

/** Newest first, one page of 50 at a time; the cursor is the last UID of the page before. */
export interface SearchPage extends MessagePage {
  /** How many messages this page read, matches or not. */
  readonly scanned: number
}

/** Messages of a folder that hold every word of query, newest first (#23). */
export function useSearch(folder: string, query: string) {
  const api = useApi()
  return useInfiniteQuery({
    queryKey: ['search', folder, query],
    initialPageParam: undefined as string | undefined,
    refetchOnWindowFocus: false,
    // A search reads much of the folder; going back to it uses the results it has, which actions keep current.
    staleTime: SEARCH_STALE_MS,
    queryFn: async ({ pageParam, signal }): Promise<SearchPage> => {
      const params = new URLSearchParams({ q: query, limit: PAGE_SIZE })
      if (pageParam) {
        params.set('cursor', pageParam)
      }
      const { data, meta } = await api.get<MessageSummary[]>(`/api/folders/${folderPath(folder)}/search?${params}`, signal)
      return {
        messages: data,
        nextCursor: typeof meta.nextCursor === 'string' ? meta.nextCursor : undefined,
        scanned: typeof meta.scanned === 'number' ? meta.scanned : 0,
      }
    },
    getNextPageParam: (last) => last.nextCursor,
  })
}

export function useMessages(folder: string) {
  const api = useApi()
  return useInfiniteQuery({
    queryKey: ['messages', folder],
    initialPageParam: undefined as string | undefined,
    // Refetching on focus would reload every page one by one.
    refetchOnWindowFocus: false,
    queryFn: async ({ pageParam, signal }): Promise<MessagePage> => {
      const query = new URLSearchParams({ limit: PAGE_SIZE })
      if (pageParam) {
        query.set('cursor', pageParam)
      }
      const { data, meta } = await api.get<MessageSummary[]>(
        `/api/folders/${folderPath(folder)}/messages?${query}`,
        signal,
      )
      return { messages: data, nextCursor: typeof meta.nextCursor === 'string' ? meta.nextCursor : undefined }
    },
    getNextPageParam: (page) => page.nextCursor,
  })
}

export function useMessage(folder: string, uid: number | undefined) {
  const api = useApi()
  return useQuery({
    queryKey: ['message', folder, uid],
    enabled: uid !== undefined,
    queryFn: async ({ signal }): Promise<MessageDetail> => {
      const { data, meta } = await api.get<{ message: MessageSummary; body: MessageBody | null }>(
        `/api/messages/${folderPath(folder)}/${uid}`,
        signal,
      )
      return { ...data, bodyTooLarge: meta.bodyTooLarge === true, bodyMissing: meta.bodyMissing === true }
    },
  })
}

/** Asks for a short-lived link to the original message (.eml). */
/** A short-lived link that downloads one of a message's attachments (#85). */
export function useAttachmentLink() {
  const api = useApi()
  return async (folder: string, uid: number, part: string, signal?: AbortSignal): Promise<string> =>
    (await api.get<{ url: string }>(`/api/messages/${folderPath(folder)}/${uid}/parts/${encodeURIComponent(part)}`, signal)).data.url
}

/**
 * Short-lived links to the images inside a message, by Content-ID. An image
 * whose link fails is left out, and the caller lists it as a file. Showing the
 * remote images reloads the message, so it gets new links: old ones expire in
 * minutes. Until they come, the data is the old links (isPlaceholderData).
 */
export function useInlineImages(folder: string, uid: number, images: readonly Attachment[], withRemote: boolean) {
  const attachmentLink = useAttachmentLink()
  return useQuery({
    queryKey: ['inline-images', folder, uid, withRemote],
    enabled: images.length > 0,
    // New links would reload the message under the reader; a message opened again needs new ones.
    staleTime: Infinity,
    gcTime: 0,
    placeholderData: keepPreviousData,
    queryFn: async ({ signal }): Promise<ReadonlyMap<string, string>> => {
      const links = new Map<string, string>()
      for (let i = 0; i < images.length; i += IMAGES_AT_ONCE) {
        signal.throwIfAborted()
        const batch = images.slice(i, i + IMAGES_AT_ONCE)
        const answers = await Promise.allSettled(batch.map((image) => attachmentLink(folder, uid, image.part, signal)))
        answers.forEach((answer, n) => {
          const id = batch[n]?.contentId
          if (id && answer.status === 'fulfilled') {
            links.set(id, answer.value)
          }
        })
      }
      return links
    },
  })
}

export function useRawLink() {
  const api = useApi()
  return async (folder: string, uid: number): Promise<string> =>
    (await api.get<{ url: string }>(`/api/messages/${folderPath(folder)}/${uid}/raw`)).data.url
}
