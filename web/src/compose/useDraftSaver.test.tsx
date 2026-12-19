import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiProvider } from '../api/ApiContext'
import { ApiError } from '../api/client'
import { fakeApi } from '../test/fakes'
import type { SendRequest } from './draft'
import { AUTOSAVE_MS, requestKey, useDraftSaver } from './useDraftSaver'

type Pending = { request: SendRequest } | { error: string } | undefined

function request(subject: string): { request: SendRequest } {
  return { request: { from: { address: 'hello@example.net' }, to: [], cc: [], bcc: [], subject, text: '' } }
}

const SAVED = (uid: number) => ({ data: { uid, modseq: uid * 10 }, meta: {} })

function setup(api = fakeApi({ 'POST /api/drafts': SAVED(5), 'DELETE /api/drafts/5': { data: null, meta: {} } }), savedUid?: number) {
  const client = new QueryClient()
  const wrapper = ({ children }: { readonly children: ReactNode }) => (
    <QueryClientProvider client={client}>
      <ApiProvider api={api}>{children}</ApiProvider>
    </QueryClientProvider>
  )
  const hook = renderHook(({ pending }: { pending: Pending }) => useDraftSaver(pending, savedUid), {
    wrapper,
    initialProps: { pending: undefined as Pending },
  })
  return { api, hook }
}

async function wait(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms)
  })
}

beforeEach(() => vi.useFakeTimers())
afterEach(() => vi.useRealTimers())

describe('useDraftSaver', () => {
  it('saves a while after the last change, then replaces that draft', async () => {
    const { api, hook } = setup()

    hook.rerender({ pending: request('A') })
    await wait(AUTOSAVE_MS / 2)
    hook.rerender({ pending: request('AB') })
    await wait(AUTOSAVE_MS / 2)
    expect(api.send).not.toHaveBeenCalled()
    await wait(AUTOSAVE_MS / 2)

    expect(api.send).toHaveBeenCalledTimes(1)
    expect(api.send).toHaveBeenLastCalledWith('POST', '/api/drafts', { ...request('AB').request, replaces: 0 })
    expect(hook.result.current.state).toEqual({ kind: 'saved' })

    hook.rerender({ pending: request('ABC') })
    await wait(AUTOSAVE_MS)
    expect(api.send).toHaveBeenLastCalledWith('POST', '/api/drafts', { ...request('ABC').request, replaces: 5 })
  })

  it('saves nothing until something changed, and nothing twice', async () => {
    const { api, hook } = setup()
    await wait(AUTOSAVE_MS * 2)
    expect(api.send).not.toHaveBeenCalled()

    hook.rerender({ pending: request('A') })
    await wait(AUTOSAVE_MS)
    await act(async () => {
      await hook.result.current.flush()
    })

    expect(api.send).toHaveBeenCalledTimes(1)
  })

  it('waits for addresses that are not finished', async () => {
    const { api, hook } = setup()

    hook.rerender({ pending: { error: 'Not an address: carol@exa' } })
    await wait(AUTOSAVE_MS)

    expect(api.send).not.toHaveBeenCalled()
    expect(hook.result.current.state.kind).toBe('waiting')
    let notSaved: string | undefined
    await act(async () => {
      notSaved = await hook.result.current.flush()
    })
    expect(notSaved).toBe('Not an address: carol@exa')
  })

  it('saves at once when flushed, as when the drawer closes', async () => {
    const { api, hook } = setup()
    hook.rerender({ pending: request('A') })

    let notSaved: string | undefined = 'unset'
    await act(async () => {
      notSaved = await hook.result.current.flush()
    })

    expect(notSaved).toBeUndefined()
    expect(api.send).toHaveBeenCalledWith('POST', '/api/drafts', { ...request('A').request, replaces: 0 })
  })

  it('saves a new draft when the one it replaces is gone', async () => {
    const api = fakeApi({})
    api.send.mockRejectedValueOnce(new ApiError(404, 'not_found', 'no such draft')).mockResolvedValueOnce(SAVED(8))
    const { hook } = setup(api, 3)
    hook.rerender({ pending: request('A') })

    await act(async () => {
      await hook.result.current.flush()
    })

    expect(api.send).toHaveBeenNthCalledWith(1, 'POST', '/api/drafts', { ...request('A').request, replaces: 3 })
    expect(api.send).toHaveBeenNthCalledWith(2, 'POST', '/api/drafts', { ...request('A').request, replaces: 0 })
  })

  it('says why a save failed, a full mailbox in words of its own', async () => {
    const api = fakeApi({ 'POST /api/drafts': new ApiError(507, 'mailbox_full', 'try again later') })
    const { hook } = setup(api)
    hook.rerender({ pending: request('A') })

    let notSaved: string | undefined
    await act(async () => {
      notSaved = await hook.result.current.flush()
    })

    expect(notSaved).toBe('Your mailbox is full.')
    expect(hook.result.current.state).toEqual({ kind: 'failed', reason: 'Your mailbox is full.' })
  })

  it('deletes the saved draft when discarded, and saves nothing after', async () => {
    const { api, hook } = setup()
    hook.rerender({ pending: request('A') })
    await act(async () => {
      await hook.result.current.flush()
    })

    await act(async () => {
      await hook.result.current.discard()
    })
    hook.rerender({ pending: request('AB') })
    await wait(AUTOSAVE_MS * 2)

    expect(api.send).toHaveBeenLastCalledWith('DELETE', '/api/drafts/5')
    expect(api.send).toHaveBeenCalledTimes(2)
  })

  it('discards a draft it opened with, without saving it', async () => {
    const { api, hook } = setup(undefined, 5)

    await act(async () => {
      await hook.result.current.discard()
    })

    expect(api.send).toHaveBeenCalledExactlyOnceWith('DELETE', '/api/drafts/5')
  })

  it('keeps saving after a discard that failed', async () => {
    const api = fakeApi({ 'POST /api/drafts': SAVED(5), 'DELETE /api/drafts/5': new ApiError(503, 'unavailable', 'try again later') })
    const { hook } = setup(api)
    hook.rerender({ pending: request('A') })
    await act(async () => {
      await hook.result.current.flush()
    })

    await act(async () => {
      await expect(hook.result.current.discard()).rejects.toThrow()
    })
    hook.rerender({ pending: request('AB') })
    await wait(AUTOSAVE_MS)

    expect(api.send).toHaveBeenLastCalledWith('POST', '/api/drafts', { ...request('AB').request, replaces: 5 })
  })

  it('saves what is unsaved when it goes away', async () => {
    const { api, hook } = setup()
    hook.rerender({ pending: request('A') })

    hook.unmount()
    await wait(0)

    expect(api.send).toHaveBeenCalledWith('POST', '/api/drafts', { ...request('A').request, replaces: 0 })
  })

  it('counts the request the files became after a save as saved, and the one it posted too (#86)', async () => {
    const withUpload = { request: { ...request('A').request, attachments: [{ uploadId: 'up1', filename: 'a.pdf', contentType: 'application/pdf' }] } }
    const asParts = { request: { ...request('A').request, forward: { folder: 'drafts', uid: 5, parts: ['2'] } } }
    const api = fakeApi({ 'POST /api/drafts': SAVED(5) })
    const onSaved = vi.fn(() => asParts.request)
    const client = new QueryClient()
    const wrapper = ({ children }: { readonly children: ReactNode }) => (
      <QueryClientProvider client={client}>
        <ApiProvider api={api}>{children}</ApiProvider>
      </QueryClientProvider>
    )
    const hook = renderHook(({ pending }: { pending: Pending }) => useDraftSaver(pending, undefined, { delayMs: 8000, onSaved }), {
      wrapper,
      initialProps: { pending: undefined as Pending },
    })

    hook.rerender({ pending: withUpload })
    await wait(AUTOSAVE_MS)
    expect(api.send).not.toHaveBeenCalled()
    await wait(8000)
    expect(api.send).toHaveBeenCalledTimes(1)
    expect(onSaved).toHaveBeenCalledWith({ uid: 5, modseq: 50 }, withUpload.request)

    hook.rerender({ pending: asParts })
    await wait(8000)
    await act(async () => {
      await hook.result.current.flush()
    })
    hook.rerender({ pending: withUpload })
    await act(async () => {
      await hook.result.current.flush()
    })

    expect(api.send).toHaveBeenCalledTimes(1)
  })

  it('saves nothing while held for a send, and again once released', async () => {
    const { api, hook } = setup()

    hook.rerender({ pending: request('A') })
    await act(async () => {
      await hook.result.current.hold()
    })
    await wait(AUTOSAVE_MS * 2)
    expect(api.send).not.toHaveBeenCalled()

    act(() => hook.result.current.release())
    hook.rerender({ pending: request('AB') })
    await wait(AUTOSAVE_MS)
    expect(api.send).toHaveBeenCalledTimes(1)
  })

  it('does not save as new when its files were parts of the draft that is gone (#86)', async () => {
    const api = fakeApi({ 'POST /api/drafts': new ApiError(404, 'not_found', 'gone') })
    const { hook } = setup(api, 9)
    const own = { request: { ...request('A').request, forward: { folder: 'drafts', uid: 9, parts: ['2'] } } }

    hook.rerender({ pending: own })
    await wait(AUTOSAVE_MS)

    expect(api.send).toHaveBeenCalledTimes(1)
    // Says what happened and what to do, not the API's generic "not found".
    expect(hook.result.current.state).toEqual({
      kind: 'failed',
      reason: 'This draft was sent or deleted elsewhere, and its attached files went with it. Remove them and attach them again to save the draft.',
    })
  })
})

describe('requestKey', () => {
  it('is the same for the same request, whatever the order of its keys and files', () => {
    const a = { ...request('A').request, forward: { folder: 'drafts', uid: 5, parts: ['3', '2'] } }
    const b = { forward: { parts: ['2', '3'], uid: 5, folder: 'drafts' }, ...request('A').request }

    expect(requestKey(a)).toBe(requestKey(b))
  })
})

