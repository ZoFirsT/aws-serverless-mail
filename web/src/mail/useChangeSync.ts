import { type QueryClient, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef } from 'react'
import { useApi } from '../api/ApiContext'
import { ApiError, type ApiClient } from '../api/client'
import { applyChanges, type MessageChanges } from './listCache'

/** How often the open mailbox asks what changed (#75). */
export const SYNC_INTERVAL_MS = 30_000
/** Asking from a little before the last modseq covers index lag; applying a change twice is harmless. */
const OVERLAP = 10
const PAGE_LIMIT = '100'
/** Pages read in one round; a longer run goes on at the next round. */
const MAX_PAGES_PER_ROUND = 10
/** Tombstones last 30 days: a mailbox away longer reloads instead. */
const RELOAD_AFTER_MS = 25 * 24 * 60 * 60 * 1000

interface SyncState {
  /** The modseq every change up to is applied; unknown until the first answer. */
  readonly modseq?: number
  /** A read cut short: where it goes on. */
  readonly since?: number
  readonly cursor?: string
  readonly syncedAt: number
}

const UNKNOWN: SyncState = { syncedAt: 0 }

function modseqOf(meta: Readonly<Record<string, unknown>>): number | undefined {
  return typeof meta.modseq === 'number' ? meta.modseq : undefined
}

function reload(client: QueryClient): void {
  void client.invalidateQueries({ queryKey: ['messages'] })
  void client.invalidateQueries({ queryKey: ['search'] })
  void client.invalidateQueries({ queryKey: ['folders'] })
}

async function start(api: ApiClient): Promise<SyncState> {
  try {
    const modseq = modseqOf((await api.get<MessageChanges>('/api/changes')).meta)
    return modseq === undefined ? UNKNOWN : { modseq, syncedAt: Date.now() }
  } catch {
    return UNKNOWN
  }
}

async function readChanges(api: ApiClient, client: QueryClient, state: SyncState & { modseq: number }): Promise<SyncState> {
  const since = state.since ?? Math.max(0, state.modseq - OVERLAP)
  let cursor = state.cursor
  let changed = false
  for (let page = 0; page < MAX_PAGES_PER_ROUND; page++) {
    const query = new URLSearchParams({ since: String(since), limit: PAGE_LIMIT })
    if (cursor) {
      query.set('cursor', cursor)
    }
    const { data, meta } = await api.get<MessageChanges>(`/api/changes?${query}`)
    changed = applyChanges(client, data) || changed
    cursor = typeof meta.nextCursor === 'string' ? meta.nextCursor : undefined
    if (!cursor) {
      if (changed) {
        void client.invalidateQueries({ queryKey: ['folders'] })
      }
      return { modseq: Math.max(state.modseq, modseqOf(meta) ?? state.modseq), syncedAt: Date.now() }
    }
  }
  if (changed) {
    void client.invalidateQueries({ queryKey: ['folders'] })
  }
  return { ...state, since, cursor }
}

/** One round: start, catch up, or reload a mailbox whose place is lost. */
async function syncRound(api: ApiClient, client: QueryClient, state: SyncState): Promise<SyncState> {
  if (state.modseq === undefined) {
    return start(api)
  }
  if (Date.now() - state.syncedAt > RELOAD_AFTER_MS) {
    reload(client)
    return start(api)
  }
  try {
    return await readChanges(api, client, { ...state, modseq: state.modseq })
  } catch (error) {
    if (error instanceof ApiError && error.status === 400) {
      reload(client)
      return start(api)
    }
    return state // offline or a server error: the next round tries again
  }
}

/**
 * Keeps every cached list, search and open message up to date with the
 * mailbox, from GET /api/changes, every half minute and when the window comes
 * back, instead of reloading whole folders (#75).
 */
export function useChangeSync(): void {
  const api = useApi()
  const client = useQueryClient()
  const state = useRef<SyncState>(UNKNOWN)
  const running = useRef(false)

  useEffect(() => {
    let stopped = false
    const run = async () => {
      if (running.current || stopped) {
        return
      }
      running.current = true
      try {
        const next = await syncRound(api, client, state.current)
        if (!stopped) {
          state.current = next
        }
      } finally {
        running.current = false
      }
    }
    const whenVisible = () => {
      if (document.visibilityState === 'visible') {
        void run()
      }
    }
    void run()
    const timer = setInterval(() => void run(), SYNC_INTERVAL_MS)
    window.addEventListener('focus', whenVisible)
    document.addEventListener('visibilitychange', whenVisible)
    return () => {
      stopped = true
      clearInterval(timer)
      window.removeEventListener('focus', whenVisible)
      document.removeEventListener('visibilitychange', whenVisible)
    }
  }, [api, client])
}
