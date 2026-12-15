import { type InfiniteData, type QueryClient, useMutation, useQueryClient } from '@tanstack/react-query'
import { useApi } from '../api/ApiContext'
import type { MessagePage } from '../api/queries'
import type { MessageDetail, MessageSummary } from '../api/types'

export interface FlagChange {
  readonly seen?: boolean
  readonly flagged?: boolean
}

function messagePath(folder: string, uid: number): string {
  return `/api/messages/${encodeURIComponent(folder)}/${uid}`
}

/** Shows a message's new flags in the open folder's list and in the reading pane. */
function showFlags(client: QueryClient, folder: string, uid: number, flags: readonly string[]): void {
  client.setQueryData<InfiniteData<MessagePage>>(['messages', folder], (data) =>
    data
      ? {
          ...data,
          pages: data.pages.map((page) => ({
            ...page,
            messages: page.messages.map((m) => (m.uid === uid ? { ...m, flags } : m)),
          })),
        }
      : data,
  )
  client.setQueryData<MessageDetail>(['message', folder, uid], (detail) =>
    detail ? { ...detail, message: { ...detail.message, flags } } : detail,
  )
}

/** Takes a message that moved away out of its folder's list. */
function dropFromList(client: QueryClient, folder: string, uid: number): void {
  client.setQueryData<InfiniteData<MessagePage>>(['messages', folder], (data) =>
    data
      ? { ...data, pages: data.pages.map((page) => ({ ...page, messages: page.messages.filter((m) => m.uid !== uid) })) }
      : data,
  )
  client.removeQueries({ queryKey: ['message', folder, uid] })
}

/** Marks, moves and deletes the user's messages in one folder (#21). */
export function useMessageActions(folder: string) {
  const api = useApi()
  const client = useQueryClient()
  const refreshFolders = () => void client.invalidateQueries({ queryKey: ['folders'] })

  const setFlags = useMutation({
    mutationFn: async ({ uid, change }: { uid: number; change: FlagChange }) =>
      (await api.send<MessageSummary>('PATCH', messagePath(folder, uid), change)).data,
    onSuccess: (message, { uid }) => {
      showFlags(client, folder, uid, message.flags)
      refreshFolders()
    },
  })

  const move = useMutation({
    mutationFn: async ({ uid, to }: { uid: number; to: string }) =>
      (await api.send<MessageSummary>('POST', `${messagePath(folder, uid)}/move`, { folder: to })).data,
    onSuccess: (_, { uid, to }) => {
      dropFromList(client, folder, uid)
      void client.invalidateQueries({ queryKey: ['messages', to] })
      refreshFolders()
    },
  })

  /** To the trash; from the trash, for good. */
  const remove = useMutation({
    mutationFn: async (uid: number) => {
      await api.send<unknown>('DELETE', messagePath(folder, uid))
    },
    onSuccess: (_, uid) => {
      dropFromList(client, folder, uid)
      void client.invalidateQueries({ queryKey: ['messages', 'trash'] })
      refreshFolders()
    },
  })

  return { setFlags, move, remove }
}
