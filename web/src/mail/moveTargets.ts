import type { Folder, MessageSummary } from '../api/types'
import { isSavedDraft } from '../compose/draft'

type Movable = Pick<MessageSummary, 'from' | 'flags'>

/**
 * The folders to offer for moving messages out of `from`. Sent is for mail I
 * sent, which a draft is not yet, and Drafts for drafts, so each can go back
 * where it came from; received mail fits neither (#114).
 */
export function moveTargets(folders: readonly Folder[], from: string, messages: readonly Movable[], mine: readonly string[]): readonly Folder[] {
  const myAddresses = new Set(mine.map((address) => address.toLowerCase()))
  const allSent = messages.every((m) => !isSavedDraft(m) && m.from.some((a) => myAddresses.has(a.email.toLowerCase())))
  const allDrafts = messages.every(isSavedDraft)
  return folders.filter((f) => f.id !== from && (f.role !== 'sent' || allSent) && (f.role !== 'drafts' || allDrafts))
}
