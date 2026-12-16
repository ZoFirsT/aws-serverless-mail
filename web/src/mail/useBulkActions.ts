import { type QueryClient, type UseMutationResult, useMutation, useQueryClient } from '@tanstack/react-query'
import { useApi } from '../api/ApiContext'
import type { MessageSummary } from '../api/types'
import { applyChanges, rememberRemoval, type RemovedMessage } from './listCache'

/** One request changes at most this many messages (#75); more go in turn. */
const MAX_PER_REQUEST = 50

export type BulkChange =
  | { readonly action: 'flags'; readonly seen?: boolean; readonly flagged?: boolean }
  | { readonly action: 'move'; readonly to: string }
  | { readonly action: 'delete' }

interface BulkAnswer {
  readonly done: readonly { readonly uid: number; readonly message?: MessageSummary }[]
  readonly failed: readonly { readonly uid: number; readonly error: string }[]
}

export interface BulkRequest {
  readonly uids: readonly number[]
  readonly change: BulkChange
}

export interface BulkOutcome {
  readonly done: readonly number[]
  readonly failed: readonly number[]
}

/** Shows the answer at once: rows that stayed get their new flags, rows that left go. */
function showAnswer(client: QueryClient, folder: string, answer: BulkAnswer): void {
  const messages: MessageSummary[] = []
  const removed: RemovedMessage[] = []
  for (const { uid, message } of answer.done) {
    if (message?.folder === folder) {
      messages.push(message)
      continue
    }
    rememberRemoval(client, folder, uid)
    // A message deleted for good has no new version: its removal outranks any.
    removed.push({ folder, uid, modseq: message?.modseq ?? Number.MAX_SAFE_INTEGER })
    if (message) {
      messages.push(message)
    }
  }
  applyChanges(client, { messages, removed })
}

/** Marks, moves or deletes several messages of one folder (#75). */
export function useBulkActions(folder: string): UseMutationResult<BulkOutcome, Error, BulkRequest> {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async ({ uids, change }: BulkRequest): Promise<BulkOutcome> => {
      const done: number[] = []
      const failed: number[] = []
      for (let i = 0; i < uids.length; i += MAX_PER_REQUEST) {
        const chunk = uids.slice(i, i + MAX_PER_REQUEST)
        const { data } = await api.send<BulkAnswer>('POST', `/api/messages/${encodeURIComponent(folder)}/bulk`, { uids: chunk, ...change })
        showAnswer(client, folder, data)
        done.push(...data.done.map((d) => d.uid))
        failed.push(...data.failed.map((f) => f.uid))
      }
      return { done, failed }
    },
    onSettled: () => void client.invalidateQueries({ queryKey: ['folders'] }),
  })
}
