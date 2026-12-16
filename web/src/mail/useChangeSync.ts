import { type QueryClient, useQueryClient } from '@tanstack/react-query'
import { useEffect } from 'react'
import { useApi } from '../api/ApiContext'
import { ApiError, type ApiClient } from '../api/client'
import { applyChanges, type MessageChanges } from './listCache'

/** How often the open mailbox asks what changed (#75). */
export const SYNC_INTERVAL_MS = 30_000
/**
 * GSI2 is eventually consistent and can show changes out of order, so each
 * round asks from this far before its place; applying a change twice is harmless.
 */
const OVERLAP = 50
const PAGE_LIMIT = '100'
/** Further behind than this many pages, reloading the lists is cheaper than patching them. */
const MAX_PAGES_PER_ROUND = 5
/** Tombstones last 30 days: a mailbox away longer reloads instead. */
const RELOAD_AFTER_MS = 25 * 24 * 60 * 60 * 1000
/** Focus and visibility both fire on return: one round is enough. */
const MIN_GAP_MS = 2_000

interface SyncState {
  /** Every change up to this modseq is applied; unknown until the first answer. */
  readonly modseq?: number
  readonly syncedAt: number
  /** The place could not be taken while lists loaded: they reload once it is. */
  readonly lost?: boolean
}

const UNKNOWN: SyncState = { syncedAt: 0 }

/** Kept per query cache, so a remount of the mail page goes on from its place. */
const states = new WeakMap<QueryClient, SyncState>()
const running = new WeakSet<QueryClient>()
const lastRun = new WeakMap<QueryClient, number>()

function modseqOf(meta: Readonly<Record<string, unknown>>): number | undefined {
  return typeof meta.modseq === 'number' ? meta.modseq : undefined
}

function reload(client: QueryClient): void {
  void client.invalidateQueries({ queryKey: ['messages'] })
  void client.invalidateQueries({ queryKey: ['search'] })
  void client.invalidateQueries({ queryKey: ['folders'] })
}

/** Takes the current modseq as the place; lists loaded before a lost place reload after it. */
async function start(api: ApiClient, client: QueryClient, reloadAfter: boolean): Promise<SyncState> {
  try {
    const modseq = modseqOf((await api.get<MessageChanges>('/api/changes')).meta)
    if (modseq === undefined) {
      return { ...UNKNOWN, lost: true }
    }
    if (reloadAfter) {
      reload(client)
    }
    return { modseq, syncedAt: Date.now() }
  } catch {
    return { ...UNKNOWN, lost: true }
  }
}

/** Reads every change after the place, or says the mailbox is too far behind (undefined). */
async function readChanges(api: ApiClient, client: QueryClient, modseq: number): Promise<SyncState | undefined> {
  const since = String(Math.max(0, modseq - OVERLAP))
  let cursor: string | undefined
  let changed = false
  for (let page = 0; page < MAX_PAGES_PER_ROUND; page++) {
    const query = new URLSearchParams({ since, limit: PAGE_LIMIT })
    if (cursor) {
      query.set('cursor', cursor)
    }
    const { data, meta } = await api.get<MessageChanges>(`/api/changes?${query}`)
    changed = applyChanges(client, data, modseq) || changed
    cursor = typeof meta.nextCursor === 'string' ? meta.nextCursor : undefined
    if (!cursor) {
      if (changed) {
        void client.invalidateQueries({ queryKey: ['folders'] })
      }
      return { modseq: Math.max(modseq, modseqOf(meta) ?? modseq), syncedAt: Date.now() }
    }
  }
  return undefined
}

/** One round: start, catch up, or reload a mailbox whose place is lost. */
async function syncRound(api: ApiClient, client: QueryClient, state: SyncState): Promise<SyncState> {
  if (state.modseq === undefined) {
    return start(api, client, state.lost === true)
  }
  if (Date.now() - state.syncedAt > RELOAD_AFTER_MS) {
    return start(api, client, true)
  }
  try {
    return (await readChanges(api, client, state.modseq)) ?? (await start(api, client, true))
  } catch (error) {
    if (error instanceof ApiError && error.status === 400) {
      return start(api, client, true)
    }
    return state // offline or a server error: the next round tries again from the same place
  }
}

async function run(api: ApiClient, client: QueryClient): Promise<void> {
  const now = Date.now()
  if (running.has(client) || now - (lastRun.get(client) ?? -MIN_GAP_MS) < MIN_GAP_MS) {
    return
  }
  running.add(client)
  lastRun.set(client, now)
  try {
    // Saved even if the page unmounted meanwhile: the next mount goes on from here.
    states.set(client, await syncRound(api, client, states.get(client) ?? UNKNOWN))
  } finally {
    running.delete(client)
  }
}

/**
 * Keeps every cached list, search and open message up to date with the
 * mailbox, from GET /api/changes, every half minute while the page is shown
 * and when it comes back, instead of reloading whole folders (#75).
 */
export function useChangeSync(): void {
  const api = useApi()
  const client = useQueryClient()

  useEffect(() => {
    const whenShown = () => {
      if (document.visibilityState === 'visible') {
        void run(api, client)
      }
    }
    whenShown()
    const timer = setInterval(whenShown, SYNC_INTERVAL_MS)
    window.addEventListener('focus', whenShown)
    document.addEventListener('visibilitychange', whenShown)
    return () => {
      clearInterval(timer)
      window.removeEventListener('focus', whenShown)
      document.removeEventListener('visibilitychange', whenShown)
    }
  }, [api, client])
}
