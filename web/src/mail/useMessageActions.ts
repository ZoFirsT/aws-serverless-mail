import { type InfiniteData, type QueryClient, type UseMutationResult, useMutation, useQueryClient } from '@tanstack/react-query'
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

type Rows = (messages: readonly MessageSummary[]) => readonly MessageSummary[]

/** Changes the rows of the folder's list and of every search in it (#23), where they are cached. */
function updateLists(client: QueryClient, folder: string, rows: Rows): void {
  const update = (data: InfiniteData<MessagePage> | undefined) =>
    data ? { ...data, pages: data.pages.map((page) => ({ ...page, messages: rows(page.messages) })) } : data
  client.setQueryData<InfiniteData<MessagePage>>(['messages', folder], update)
  client.setQueriesData<InfiniteData<MessagePage>>({ queryKey: ['search', folder] }, update)
}

/** Shows a message's new flags in the open folder's lists and in the reading pane. */
function showFlags(client: QueryClient, folder: string, uid: number, flags: readonly string[]): void {
  updateLists(client, folder, (messages) => messages.map((m) => (m.uid === uid ? { ...m, flags } : m)))
  client.setQueryData<MessageDetail>(['message', folder, uid], (detail) =>
    detail ? { ...detail, message: { ...detail.message, flags } } : detail,
  )
}

/** Takes a message that moved away out of its folder's lists. */
function dropFromList(client: QueryClient, folder: string, uid: number): void {
  updateLists(client, folder, (messages) => messages.filter((m) => m.uid !== uid))
  client.removeQueries({ queryKey: ['message', folder, uid] })
}

interface FlagRequest {
  readonly uid: number
  readonly change: FlagChange
}

interface MoveRequest {
  readonly uid: number
  readonly to: string
}

export interface MessageActions {
  readonly setFlags: UseMutationResult<MessageSummary, Error, FlagRequest>
  /** The same change, for marking a message read when it opens: its failure is not the user's to see. */
  readonly markReadOnOpen: UseMutationResult<MessageSummary, Error, FlagRequest>
  readonly move: UseMutationResult<MessageSummary, Error, MoveRequest>
  readonly remove: UseMutationResult<void, Error, number>
}

/** Marks, moves and deletes the user's messages in one folder (#21). */
export function useMessageActions(folder: string): MessageActions {
  const api = useApi()
  const client = useQueryClient()
  const refreshFolders = () => void client.invalidateQueries({ queryKey: ['folders'] })
  const flagsOptions = {
    mutationFn: async ({ uid, change }: FlagRequest) =>
      (await api.send<MessageSummary>('PATCH', messagePath(folder, uid), change)).data,
    onSuccess: (message: MessageSummary, { uid }: FlagRequest) => {
      showFlags(client, folder, uid, message.flags)
      refreshFolders()
    },
  }
  const setFlags = useMutation(flagsOptions)
  const markReadOnOpen = useMutation(flagsOptions)

  const move = useMutation({
    mutationFn: async ({ uid, to }: MoveRequest) =>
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

  return { setFlags, markReadOnOpen, move, remove }
}
