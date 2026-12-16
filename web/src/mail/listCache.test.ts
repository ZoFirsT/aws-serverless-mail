import { type InfiniteData, QueryClient } from '@tanstack/react-query'
import { describe, expect, it } from 'vitest'
import type { MessagePage } from '../api/queries'
import type { MessageDetail, MessageSummary } from '../api/types'
import { applyChanges } from './listCache'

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

describe('applyChanges', () => {
  it('puts a new message where it belongs, newest first, and drops removed ones', () => {
    const client = new QueryClient()
    client.setQueryData(['messages', 'inbox'], list([[msg('inbox', 9), msg('inbox', 7)], [msg('inbox', 5)]]))

    const changed = applyChanges(client, { messages: [msg('inbox', 10), msg('inbox', 6)], removed: [{ folder: 'inbox', uid: 7, modseq: 11 }] })

    expect(uidsOf(client, ['messages', 'inbox'])).toEqual([[10, 9], [6, 5]])
    expect(changed).toBe(true)
  })

  it('updates a loaded message in place and leaves out one older than what is loaded', () => {
    const client = new QueryClient()
    client.setQueryData(['messages', 'inbox'], list([[msg('inbox', 9), msg('inbox', 7)]], 'older'))
    client.setQueryData<MessageDetail>(['message', 'inbox', 9], { message: msg('inbox', 9), text: 'hi' } as unknown as MessageDetail)

    applyChanges(client, { messages: [msg('inbox', 9, { flags: ['\\Seen'] }), msg('inbox', 2)], removed: [] })

    const rows = client.getQueryData<InfiniteData<MessagePage>>(['messages', 'inbox'])?.pages[0]?.messages
    expect(rows?.map((m) => m.uid)).toEqual([9, 7])
    expect(rows?.[0]?.flags).toEqual(['\\Seen'])
    expect(client.getQueryData<MessageDetail>(['message', 'inbox', 9])?.message.flags).toEqual(['\\Seen'])
  })

  it('updates searches but never adds to them, and forgets a removed message', () => {
    const client = new QueryClient()
    client.setQueryData(['search', 'inbox', 'report'], list([[msg('inbox', 9)]]))
    client.setQueryData(['message', 'inbox', 9], { message: msg('inbox', 9) })

    applyChanges(client, { messages: [msg('inbox', 12)], removed: [{ folder: 'inbox', uid: 9, modseq: 13 }] })

    expect(uidsOf(client, ['search', 'inbox', 'report'])).toEqual([[]])
    expect(client.getQueryData(['message', 'inbox', 9])).toBeUndefined()
  })

  it('says nothing changed for an empty batch and leaves folders not loaded alone', () => {
    const client = new QueryClient()

    expect(applyChanges(client, { messages: [], removed: [] })).toBe(false)
    expect(applyChanges(client, { messages: [msg('archive', 3)], removed: [] })).toBe(true)
    expect(client.getQueryData(['messages', 'archive'])).toBeUndefined()
  })
})
