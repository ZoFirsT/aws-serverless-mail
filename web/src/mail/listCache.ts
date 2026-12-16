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
type Pages = (pages: readonly MessagePage[]) => MessagePage[]

function updatePages(client: QueryClient, key: readonly unknown[], pages: Pages, exact: boolean): void {
  const update = (data: InfiniteData<MessagePage> | undefined) => (data ? { ...data, pages: pages(data.pages) } : data)
  if (exact) {
    client.setQueryData<InfiniteData<MessagePage>>(key, update)
    return
  }
  client.setQueriesData<InfiniteData<MessagePage>>({ queryKey: key }, update)
}

/** Changes the rows of the folder's list and of every search in it (#23), where they are cached. */
export function updateLists(client: QueryClient, folder: string, rows: Rows): void {
  const pages: Pages = (list) => list.map((page) => ({ ...page, messages: rows(page.messages) }))
  updatePages(client, ['messages', folder], pages, true)
  updatePages(client, ['search', folder], pages, false)
}

/**
 * Puts a message into a loaded folder list, newest (highest UID) first, on
 * the page it belongs to. One older than every loaded row waits for its page,
 * unless the list is loaded to its end.
 */
function insertRow(pages: readonly MessagePage[], message: MessageSummary): MessagePage[] {
  const at = pages.findIndex((page) => page.messages.some((m) => m.uid < message.uid))
  const last = pages.length - 1
  const target = at >= 0 ? at : pages[last]?.nextCursor === undefined ? last : -1
  return pages.map((page, i) => {
    if (i !== target) {
      return page
    }
    const rows = [...page.messages, message].sort((a, b) => b.uid - a.uid)
    return { ...page, messages: rows }
  })
}

function applyMessage(client: QueryClient, message: MessageSummary): void {
  const replace: Rows = (rows) => rows.map((m) => (m.uid === message.uid ? message : m))
  updatePages(client, ['search', message.folder], (pages) => pages.map((p) => ({ ...p, messages: replace(p.messages) })), false)
  updatePages(
    client,
    ['messages', message.folder],
    (pages) =>
      pages.some((p) => p.messages.some((m) => m.uid === message.uid))
        ? pages.map((p) => ({ ...p, messages: replace(p.messages) }))
        : insertRow(pages, message),
    true,
  )
  client.setQueryData<MessageDetail>(['message', message.folder, message.uid], (detail) =>
    detail ? { ...detail, message: { ...detail.message, flags: message.flags, delivery: message.delivery } } : detail,
  )
}

/** Applies a batch of changes to every cached list, search and open message. Says whether there were any. */
export function applyChanges(client: QueryClient, changes: MessageChanges): boolean {
  for (const gone of changes.removed) {
    updateLists(client, gone.folder, (rows) => rows.filter((m) => m.uid !== gone.uid))
    client.removeQueries({ queryKey: ['message', gone.folder, gone.uid], exact: true })
  }
  for (const message of changes.messages) {
    applyMessage(client, message)
  }
  return changes.messages.length + changes.removed.length > 0
}
