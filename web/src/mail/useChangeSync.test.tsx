import { type InfiniteData, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiProvider } from '../api/ApiContext'
import { ApiError } from '../api/client'
import type { MessagePage } from '../api/queries'
import type { MessageSummary } from '../api/types'
import { fakeApi } from '../test/fakes'
import { SYNC_INTERVAL_MS, useChangeSync } from './useChangeSync'

function msg(uid: number): MessageSummary {
  return {
    folder: 'inbox', uid, threadId: `t${uid}`, internalDate: '2026-12-16T00:00:00Z', size: 1, subject: `m${uid}`,
    from: [], to: [], snippet: '', hasAttachments: false, flags: [], modseq: uid,
  }
}

function changes(messages: MessageSummary[], modseq: number, nextCursor?: string) {
  return { data: { messages, removed: [] }, meta: nextCursor ? { modseq, nextCursor } : { modseq } }
}

function setup(routes: Parameters<typeof fakeApi>[0]) {
  const api = fakeApi(routes)
  const client = new QueryClient()
  client.setQueryData<InfiniteData<MessagePage>>(['messages', 'inbox'], { pages: [{ messages: [msg(5)] }], pageParams: [undefined] })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>
      <ApiProvider api={api}>{children}</ApiProvider>
    </QueryClientProvider>
  )
  renderHook(() => useChangeSync(), { wrapper })
  return { api, client }
}

const inboxUids = (client: QueryClient) =>
  client.getQueryData<InfiniteData<MessagePage>>(['messages', 'inbox'])?.pages.flatMap((p) => p.messages.map((m) => m.uid))

async function tick(ms = SYNC_INTERVAL_MS) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms)
  })
}

describe('useChangeSync', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  it('starts from the current modseq, then applies changes since, with a little overlap', async () => {
    const { api, client } = setup({
      '/api/changes': changes([], 20),
      '/api/changes?since=10&limit=100': changes([msg(6)], 21),
    })
    await tick(0)
    expect(api.get).toHaveBeenCalledWith('/api/changes')

    await tick()

    expect(api.get).toHaveBeenLastCalledWith('/api/changes?since=10&limit=100')
    expect(inboxUids(client)).toEqual([6, 5])
  })

  it('follows a cursor to the end before moving its modseq on', async () => {
    const { api, client } = setup({
      '/api/changes': changes([], 20),
      '/api/changes?since=10&limit=100': changes([msg(6)], 21, 'c1'),
      '/api/changes?since=10&limit=100&cursor=c1': changes([msg(7)], 25),
      '/api/changes?since=15&limit=100': changes([], 25),
    })
    await tick(0)
    await tick()
    expect(inboxUids(client)).toEqual([7, 6, 5])

    await tick()

    expect(api.get).toHaveBeenLastCalledWith('/api/changes?since=15&limit=100')
  })

  it('starts over when the server refuses where it stood', async () => {
    const { api, client } = setup({
      '/api/changes': changes([], 20),
      '/api/changes?since=10&limit=100': new ApiError(400, 'bad_request', 'invalid request'),
    })
    const invalidate = vi.spyOn(client, 'invalidateQueries')
    await tick(0)

    await tick()

    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['messages'] })
    expect(api.get).toHaveBeenLastCalledWith('/api/changes')
  })

  it('refreshes the folder counts only when something changed', async () => {
    const { client } = setup({
      '/api/changes': changes([], 20),
      '/api/changes?since=10&limit=100': changes([], 20),
    })
    const invalidate = vi.spyOn(client, 'invalidateQueries')
    await tick(0)

    await tick()

    expect(invalidate).not.toHaveBeenCalledWith({ queryKey: ['folders'] })
  })
})
