import { type InfiniteData, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, renderHook } from '@testing-library/react'
import { type ReactNode, StrictMode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiProvider } from '../api/ApiContext'
import { ApiError } from '../api/client'
import type { MessagePage } from '../api/queries'
import type { MessageSummary } from '../api/types'
import { fakeApi } from '../test/fakes'
import { SYNC_INTERVAL_MS, useChangeSync } from './useChangeSync'

function msg(uid: number, modseq = uid): MessageSummary {
  return {
    folder: 'inbox', uid, threadId: `t${uid}`, internalDate: '2026-12-16T00:00:00Z', size: 1, subject: `m${uid}`,
    from: [], to: [], snippet: '', hasAttachments: false, flags: [], modseq,
  }
}

function changes(messages: MessageSummary[], modseq: number, nextCursor?: string) {
  return { data: { messages, removed: [] }, meta: nextCursor ? { modseq, nextCursor } : { modseq } }
}

type Routes = Parameters<typeof fakeApi>[0]

function setup(routes: Routes, options: { strict?: boolean; client?: QueryClient } = {}) {
  const api = fakeApi(routes)
  const client = options.client ?? new QueryClient()
  client.setQueryData<InfiniteData<MessagePage>>(['messages', 'inbox'], { pages: [{ messages: [msg(5)] }], pageParams: [undefined] })
  const wrapper = ({ children }: { children: ReactNode }) => {
    const tree = (
      <QueryClientProvider client={client}>
        <ApiProvider api={api}>{children}</ApiProvider>
      </QueryClientProvider>
    )
    return options.strict ? <StrictMode>{tree}</StrictMode> : tree
  }
  const hook = renderHook(() => useChangeSync(), { wrapper })
  return { api, client, hook }
}

const inboxUids = (client: QueryClient) =>
  client.getQueryData<InfiniteData<MessagePage>>(['messages', 'inbox'])?.pages.flatMap((p) => p.messages.map((m) => m.uid))
const paths = (api: ReturnType<typeof fakeApi>) => api.get.mock.calls.map((call: unknown[]) => call[0])

async function tick(ms = SYNC_INTERVAL_MS) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms)
  })
}

const START = { '/api/changes': changes([], 100) }

describe('useChangeSync', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('takes its place, then applies changes from a little before it', async () => {
    const { api, client } = setup({ ...START, '/api/changes?since=50&limit=100': changes([msg(6, 101)], 101) })
    await tick(0)

    await tick()

    expect(paths(api)).toEqual(['/api/changes', '/api/changes?since=50&limit=100'])
    expect(inboxUids(client)).toEqual([6, 5])
  })

  it('follows a cursor to the end, then goes on from the new place', async () => {
    const { api, client } = setup({
      ...START,
      '/api/changes?since=50&limit=100': changes([msg(6, 101)], 101, 'c1'),
      '/api/changes?since=50&limit=100&cursor=c1': changes([msg(7, 120)], 120),
      '/api/changes?since=70&limit=100': changes([], 120),
    })
    await tick(0)
    await tick()
    expect(inboxUids(client)).toEqual([7, 6, 5])

    await tick()

    expect(paths(api).at(-1)).toBe('/api/changes?since=70&limit=100')
  })

  it('starts over and reloads when the server refuses its place', async () => {
    const { api, client } = setup({ ...START, '/api/changes?since=50&limit=100': new ApiError(400, 'bad_request', 'invalid request') })
    const invalidate = vi.spyOn(client, 'invalidateQueries')
    await tick(0)

    await tick()

    expect(paths(api).at(-1)).toBe('/api/changes')
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['messages'] })
  })

  it('reloads instead of patching when it is far behind', async () => {
    const routes: Routes = { ...START, '/api/changes?since=50&limit=100': changes([], 100, 'c0') }
    for (let i = 0; i < 5; i++) {
      routes[`/api/changes?since=50&limit=100&cursor=c${i}`] = changes([], 100, `c${i + 1}`)
    }
    const { client } = setup(routes)
    const invalidate = vi.spyOn(client, 'invalidateQueries')
    await tick(0)

    await tick()

    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['messages'] })
  })

  it('keeps its place through a server error and does not refresh folders for an old change', async () => {
    const { api, client } = setup({ ...START, '/api/changes?since=50&limit=100': new ApiError(503, 'unavailable', 'later') })
    const invalidate = vi.spyOn(client, 'invalidateQueries')
    await tick(0)
    await tick()
    expect(paths(api).at(-1)).toBe('/api/changes?since=50&limit=100')

    api.get.mockImplementation(async (path: string) => {
      if (path === '/api/changes?since=50&limit=100') {
        return changes([msg(5, 90)], 100)
      }
      throw new ApiError(404, 'not_found', path)
    })
    await tick()

    expect(paths(api).at(-1)).toBe('/api/changes?since=50&limit=100')
    expect(invalidate).not.toHaveBeenCalled()
  })

  it('syncs once under StrictMode and keeps its place across a remount', async () => {
    const client = new QueryClient()
    const routes = { ...START, '/api/changes?since=50&limit=100': changes([], 100) }
    const first = setup(routes, { strict: true, client })
    await tick(0)
    expect(paths(first.api)).toEqual(['/api/changes'])
    first.hook.unmount()

    const second = setup(routes, { client })
    await tick(SYNC_INTERVAL_MS)

    expect(paths(second.api)).toEqual(['/api/changes?since=50&limit=100'])
  })

  it('reloads once the place can be taken after a failed start', async () => {
    const { api, client } = setup({ '/api/changes': new ApiError(503, 'unavailable', 'later') })
    const invalidate = vi.spyOn(client, 'invalidateQueries')
    await tick(0)
    api.get.mockResolvedValue(changes([], 100))

    await tick()

    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['messages'] })
  })

  it('does not ask while the page is hidden', async () => {
    const hidden = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    const { api } = setup(START)

    await tick()

    expect(api.get).not.toHaveBeenCalled()
    hidden.mockReturnValue('visible')
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'))
      await vi.advanceTimersByTimeAsync(0)
    })
    expect(paths(api)).toEqual(['/api/changes'])
  })
})
