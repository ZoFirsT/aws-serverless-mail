import type { InfiniteData, QueryClient } from '@tanstack/react-query'
import type { MessagePage } from '../api/queries'
import type { MessageDetail, MessageSummary } from '../api/types'

/** A message that left a folder: moved, deleted, or a draft replaced (#75). */
export interface RemovedMessage {
  readonly folder: string
  readonly uid: number
  readonly modseq: number
}

export interface MessageChanges {
  readonly messages: readonly MessageSummary[]
  readonly removed: readonly RemovedMessage[]
}

type Rows = (messages: readonly MessageSummary[]) => readonly MessageSummary[]
type List = InfiniteData<MessagePage>

/** Changes the rows of the folder's list and of every search in it (#23), where they are cached. */
export function updateLists(client: QueryClient, folder: string, rows: Rows): void {
  const update = (data: List | undefined) =>
    data ? { ...data, pages: data.pages.map((page) => ({ ...page, messages: rows(page.messages) })) } : data
  client.setQueryData<List>(['messages', folder], update)
  client.setQueriesData<List>({ queryKey: ['search', folder] }, update)
}

/** How long a row the user removed here stays out, whatever a late change says. */
const LOCAL_REMOVAL_MS = 2 * 60 * 1000
const localRemovals = new WeakMap<QueryClient, Map<string, number>>()
const rowKey = (folder: string, uid: number) => `${folder}#${uid}`

/** Remembers that the user moved or deleted a message here, so a change from before it cannot bring it back. */
export function rememberRemoval(client: QueryClient, folder: string, uid: number): void {
  const removals = localRemovals.get(client) ?? new Map<string, number>()
  removals.set(rowKey(folder, uid), Date.now() + LOCAL_REMOVAL_MS)
  localRemovals.set(client, removals)
}

function removedHere(client: QueryClient, folder: string, uid: number): boolean {
  const until = localRemovals.get(client)?.get(rowKey(folder, uid))
  return until !== undefined && until > Date.now()
}

/** One folder's part of a batch: the newest word on each UID. */
interface FolderBatch {
  readonly removed: Map<number, number>
  readonly messages: Map<number, MessageSummary>
}

function byFolder(changes: MessageChanges): Map<string, FolderBatch> {
  const batches = new Map<string, FolderBatch>()
  const batchOf = (folder: string): FolderBatch => {
    const found = batches.get(folder) ?? { removed: new Map(), messages: new Map() }
    batches.set(folder, found)
    return found
  }
  for (const gone of changes.removed) {
    const batch = batchOf(gone.folder)
    batch.removed.set(gone.uid, Math.max(gone.modseq, batch.removed.get(gone.uid) ?? -1))
  }
  for (const message of changes.messages) {
    const batch = batchOf(message.folder)
    const known = batch.messages.get(message.uid)
    if (!known || known.modseq < message.modseq) {
      batch.messages.set(message.uid, message)
    }
  }
  for (const batch of batches.values()) {
    for (const [uid, message] of batch.messages) {
      const gone = batch.removed.get(uid)
      if (gone !== undefined && gone >= message.modseq) {
        batch.messages.delete(uid)
      } else if (gone !== undefined) {
        batch.removed.delete(uid)
      }
    }
  }
  return batches
}

/** The rows with removals dropped and newer versions in place; the same array when nothing changed. */
function patchRows(rows: readonly MessageSummary[], batch: FolderBatch): readonly MessageSummary[] {
  let changed = false
  const next: MessageSummary[] = []
  for (const row of rows) {
    if (batch.removed.has(row.uid)) {
      changed = true
      continue
    }
    const update = batch.messages.get(row.uid)
    changed ||= update !== undefined && update.modseq > row.modseq
    next.push(update && update.modseq > row.modseq ? update : row)
  }
  return changed ? next : rows
}

/**
 * The page a new row belongs on: lists are newest (highest UID) first. One
 * older than every loaded row waits for its page, unless the list is loaded
 * to its end.
 */
function pageFor(pages: readonly MessagePage[], uid: number): number {
  const at = pages.findIndex((page) => page.messages.some((m) => m.uid < uid))
  const last = pages.length - 1
  return at >= 0 ? at : pages[last]?.nextCursor === undefined ? last : -1
}

function patchList(client: QueryClient, folder: string, list: List, batch: FolderBatch): List {
  const loaded = new Set(list.pages.flatMap((page) => page.messages.map((m) => m.uid)))
  const inserts = new Map<number, MessageSummary[]>()
  for (const message of batch.messages.values()) {
    const at = loaded.has(message.uid) || removedHere(client, folder, message.uid) ? -1 : pageFor(list.pages, message.uid)
    if (at >= 0) {
      inserts.set(at, [...(inserts.get(at) ?? []), message])
    }
  }
  let changed = inserts.size > 0
  const pages = list.pages.map((page, i) => {
    const rows = patchRows(page.messages, batch)
    const added = inserts.get(i)
    if (rows === page.messages && !added) {
      return page
    }
    changed = true
    return { ...page, messages: added ? [...rows, ...added].sort((a, b) => b.uid - a.uid) : rows }
  })
  return changed ? { ...list, pages } : list
}

/** Writes a patched list back only when it changed; a list mid-fetch is fetched again, so the fetch cannot undo the patch. */
function writeList(client: QueryClient, key: readonly unknown[], list: List, patched: List): void {
  if (patched === list) {
    return
  }
  client.setQueryData<List>(key, patched)
  if (client.isFetching({ queryKey: key, exact: true }) > 0) {
    void client.invalidateQueries({ queryKey: key, exact: true })
  }
}

function applyFolder(client: QueryClient, folder: string, batch: FolderBatch): void {
  const key = ['messages', folder]
  const list = client.getQueryData<List>(key)
  if (list) {
    writeList(client, key, list, patchList(client, folder, list, batch))
  }
  for (const [searchKey, search] of client.getQueriesData<List>({ queryKey: ['search', folder] })) {
    if (search) {
      const pages = search.pages.map((page) => {
        const rows = patchRows(page.messages, batch)
        return rows === page.messages ? page : { ...page, messages: rows }
      })
      writeList(client, searchKey, search, pages.every((page, i) => page === search.pages[i]) ? search : { ...search, pages })
    }
  }
  for (const uid of batch.removed.keys()) {
    if (client.getQueryData(['message', folder, uid]) !== undefined) {
      void client.invalidateQueries({ queryKey: ['message', folder, uid], exact: true })
    }
  }
  for (const message of batch.messages.values()) {
    const detail = client.getQueryData<MessageDetail>(['message', folder, message.uid])
    if (detail && detail.message.modseq < message.modseq) {
      const { flags, delivery, modseq } = message
      client.setQueryData<MessageDetail>(['message', folder, message.uid], { ...detail, message: { ...detail.message, flags, delivery, modseq } })
    }
  }
}

/**
 * Applies a batch of changes to every cached list, search and open message,
 * where it is newer than what is cached. Says whether any change is newer than
 * after, the modseq already applied: a replayed overlap is not news.
 */
export function applyChanges(client: QueryClient, changes: MessageChanges, after = -1): boolean {
  for (const [folder, batch] of byFolder(changes)) {
    applyFolder(client, folder, batch)
  }
  return [...changes.messages, ...changes.removed].some((change) => change.modseq > after)
}
