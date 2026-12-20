import type { MessageSummary } from '../api/types'

function timeOf(iso: string): number {
  const time = Date.parse(iso)
  return Number.isNaN(time) ? 0 : time
}

/**
 * By date, newest first. The API lists a folder by UID, the order in which
 * messages came into it, so an old message that was just moved in came first
 * (#114). Only what is loaded can be ordered: older pages may still hold newer
 * mail, which takes its place among the rows once it loads.
 */
export function newestFirst<T extends Pick<MessageSummary, 'uid' | 'internalDate'>>(messages: readonly T[]): T[] {
  return messages
    .map((message) => ({ message, time: timeOf(message.internalDate) }))
    .sort((a, b) => b.time - a.time || b.message.uid - a.message.uid)
    .map(({ message }) => message)
}
