import { type InfiniteData, QueryClient } from '@tanstack/react-query'
import { describe, expect, it, vi } from 'vitest'
import type { MessagePage } from '../api/queries'
import type { MessageDetail, MessageSummary } from '../api/types'
import { applyChanges, rememberRemoval } from './listCache'

function msg(folder: string, uid: number, overrides: Partial<MessageSummary> = {}): MessageSummary {
  return {
    folder, uid, threadId: `t${uid}`, internalDate: '2026-12-16T00:00:00Z', size: 1, subject: `m${uid}`,
    from: [], to: [], snippet: '', hasAttachments: false, flags: [], modseq: uid, ...overrides,
  }
}

function list(pages: (readonly MessageSummary[])[], lastCursor?: string): InfiniteData<MessagePage> {
  return {
    pages: pages.map((messages, i) => ({ messages, nextCursor: i === pages.length - 1 ? lastCursor : 'more' })),
    pageParams: pages.map(() => undefined),
  }
}

function uidsOf(client: QueryClient, key: readonly unknown[]): number[][] {
  return (client.getQueryData<InfiniteData<MessagePage>>(key)?.pages ?? []).map((p) => p.messages.map((m) => m.uid))
}

const detail = (message: MessageSummary) => ({ message, text: 'hi' }) as unknown as MessageDetail

describe('applyChanges', () => {
  it('puts a new message on the page it belongs to, newest first, and drops removed ones', () => {
    const client = new QueryClient()
    client.setQueryData(['messages', 'inbox'], list([[msg('inbox', 9), msg('inbox', 7)], [msg('inbox', 5)]]))

    applyChanges(client, { messages: [msg('inbox', 10), msg('inbox', 6)], removed: [{ folder: 'inbox', uid: 7, modseq: 11 }] })

    expect(uidsOf(client, ['messages', 'inbox'])).toEqual([[10, 9], [6, 5]])
  })

  it('updates a row and the open message only with a newer version', () => {
    const client = new QueryClient()
    client.setQueryData(['messages', 'inbox'], list([[msg('inbox', 9, { modseq: 30, flags: ['\\Seen'] })]]))
    client.setQueryData(['message', 'inbox', 9], detail(msg('inbox', 9, { modseq: 30, flags: ['\\Seen'] })))

    applyChanges(client, { messages: [msg('inbox', 9, { modseq: 20 })], removed: [] })
    expect(client.getQueryData<InfiniteData<MessagePage>>(['messages', 'inbox'])?.pages[0]?.messages[0]?.flags).toEqual(['\\Seen'])

    applyChanges(client, { messages: [msg('inbox', 9, { modseq: 31, flags: ['\\Flagged'] })], removed: [] })
    expect(client.getQueryData<InfiniteData<MessagePage>>(['messages', 'inbox'])?.pages[0]?.messages[0]?.flags).toEqual(['\\Flagged'])
    expect(client.getQueryData<MessageDetail>(['message', 'inbox', 9])?.message).toMatchObject({ flags: ['\\Flagged'], modseq: 31 })
  })

  it('leaves out a message older than every loaded row while more pages remain', () => {
    const client = new QueryClient()
    client.setQueryData(['messages', 'inbox'], list([[msg('inbox', 9), msg('inbox', 7)]], 'older'))

    applyChanges(client, { messages: [msg('inbox', 2)], removed: [] })

    expect(uidsOf(client, ['messages', 'inbox'])).toEqual([[9, 7]])
  })

  it('moves a message between two loaded folders in one batch', () => {
    const client = new QueryClient()
    client.setQueryData(['messages', 'inbox'], list([[msg('inbox', 4), msg('inbox', 3)]]))
    client.setQueryData(['messages', 'archive'], list([[msg('archive', 8)]]))

    applyChanges(client, { messages: [msg('archive', 9, { modseq: 12 })], removed: [{ folder: 'inbox', uid: 4, modseq: 12 }] })

    expect(uidsOf(client, ['messages', 'inbox'])).toEqual([[3]])
    expect(uidsOf(client, ['messages', 'archive'])).toEqual([[9, 8]])
  })

  it('lets a later removal win over an earlier version of the same message', () => {
    const client = new QueryClient()
    client.setQueryData(['messages', 'inbox'], list([[msg('inbox', 3)]]))

    applyChanges(client, { messages: [msg('inbox', 7, { modseq: 7 })], removed: [{ folder: 'inbox', uid: 7, modseq: 8 }] })

    expect(uidsOf(client, ['messages', 'inbox'])).toEqual([[3]])
  })

  it('does not bring back a message the user just removed here', () => {
    const client = new QueryClient()
    client.setQueryData(['messages', 'inbox'], list([[msg('inbox', 3)]]))
    rememberRemoval(client, 'inbox', 7)

    applyChanges(client, { messages: [msg('inbox', 7)], removed: [] })

    expect(uidsOf(client, ['messages', 'inbox'])).toEqual([[3]])
  })

  it('updates searches but never adds to them, and refreshes an open message that left', () => {
    const client = new QueryClient()
    client.setQueryData(['search', 'inbox', 'report'], list([[msg('inbox', 9)]]))
    client.setQueryData(['message', 'inbox', 9], detail(msg('inbox', 9)))
    const invalidate = vi.spyOn(client, 'invalidateQueries')

    applyChanges(client, { messages: [msg('inbox', 12)], removed: [{ folder: 'inbox', uid: 9, modseq: 13 }] })

    expect(uidsOf(client, ['search', 'inbox', 'report'])).toEqual([[]])
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['message', 'inbox', 9], exact: true })
  })

  it('keeps the same list when nothing in it changed', () => {
    const client = new QueryClient()
    const inbox = list([[msg('inbox', 9)]], 'older')
    const search = list([[msg('inbox', 9)]])
    client.setQueryData(['messages', 'inbox'], inbox)
    client.setQueryData(['search', 'inbox', 'x'], search)

    applyChanges(client, { messages: [msg('inbox', 9), msg('inbox', 1)], removed: [{ folder: 'archive', uid: 2, modseq: 3 }] })

    expect(client.getQueryData(['messages', 'inbox'])).toBe(inbox)
    expect(client.getQueryData(['search', 'inbox', 'x'])).toBe(search)
  })

  it('counts as news only changes newer than what was applied, and leaves folders not loaded alone', () => {
    const client = new QueryClient()

    expect(applyChanges(client, { messages: [], removed: [] })).toBe(false)
    expect(applyChanges(client, { messages: [msg('archive', 3)], removed: [] }, 3)).toBe(false)
    expect(applyChanges(client, { messages: [msg('archive', 4)], removed: [] }, 3)).toBe(true)
    expect(client.getQueryData(['messages', 'archive'])).toBeUndefined()
  })
})
