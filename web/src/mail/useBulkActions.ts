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
  /** Done messages no longer in the folder: moved or deleted. */
  readonly left: readonly number[]
  /** A request that failed as a whole; the requests before it still count. */
  readonly error?: Error
}

/** Shows the answer at once: rows that stayed get their new flags, rows that left go. Returns the UIDs that left. */
function showAnswer(client: QueryClient, folder: string, change: BulkChange, answer: BulkAnswer): number[] {
  const messages: MessageSummary[] = []
  const removed: RemovedMessage[] = []
  for (const { uid, message } of answer.done) {
    if (message?.folder === folder) {
      messages.push(message)
      continue
    }
    if (!message && change.action !== 'delete') {
      continue // nothing to show; the next sync says what became of it
    }
    rememberRemoval(client, folder, uid)
    // A message deleted for good has no new version: its removal outranks any.
    removed.push({ folder, uid, modseq: message?.modseq ?? Number.MAX_SAFE_INTEGER })
    if (message) {
      messages.push(message)
    }
  }
  applyChanges(client, { messages, removed })
  return removed.map((r) => r.uid)
}

/** Marks, moves or deletes several messages of one folder (#75). It does not throw: a failed request is part of the outcome. */
export function useBulkActions(folder: string): UseMutationResult<BulkOutcome, Error, BulkRequest> {
  const api = useApi()
  const client = useQueryClient()
  return useMutation({
    mutationFn: async ({ uids, change }: BulkRequest): Promise<BulkOutcome> => {
      const done: number[] = []
      const failed: number[] = []
      const left: number[] = []
      for (let i = 0; i < uids.length; i += MAX_PER_REQUEST) {
        const chunk = uids.slice(i, i + MAX_PER_REQUEST)
        try {
          const { data } = await api.send<BulkAnswer>('POST', `/api/messages/${encodeURIComponent(folder)}/bulk`, { uids: chunk, ...change })
          left.push(...showAnswer(client, folder, change, data))
          done.push(...data.done.map((d) => d.uid))
          failed.push(...data.failed.map((f) => f.uid))
        } catch (error) {
          failed.push(...uids.slice(i))
          return { done, failed, left, error: error instanceof Error ? error : new Error(String(error)) }
        }
      }
      return { done, failed, left }
    },
    onSettled: () => void client.invalidateQueries({ queryKey: ['folders'] }),
  })
}
