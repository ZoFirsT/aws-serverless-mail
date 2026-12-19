import { useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useApi } from '../api/ApiContext'
import { ApiError, errorMessage } from '../api/client'
import type { SendRequest } from './draft'
import type { SavedPart } from './attachments'
import type { Messages } from '../i18n/messages'
import { useI18n } from '../i18n/useI18n'

/** How long after the last change a draft is saved. */
export const AUTOSAVE_MS = 2000
/** With files, a save rewrites them all (#86): it waits longer. */
export const AUTOSAVE_WITH_FILES_MS = 8000

const NOT_FOUND = 404

export type SaveState =
  | { readonly kind: 'idle' }
  | { readonly kind: 'saving' }
  | { readonly kind: 'saved' }
  /** The draft cannot be saved as it is, such as while an address is half typed. */
  | { readonly kind: 'waiting'; readonly reason: string }
  | { readonly kind: 'failed'; readonly reason: string }

export interface DraftSaver {
  readonly state: SaveState
  /** Saves what is unsaved now; resolves to why it could not be saved, or undefined once it is. */
  readonly flush: () => Promise<string | undefined>
  /** Stops saving, and deletes the saved draft, as once it is sent or thrown away. */
  readonly discard: () => Promise<void>
  /** Pauses saving, once the save under way is done, as while the message is sent. */
  readonly hold: () => Promise<void>
  /** Saves again after hold, as when the send failed. */
  readonly release: () => void
}

/**
 * A request's key: its JSON with object keys sorted, and its files in any
 * order, so the same request is always the same key, however it was built.
 */
export function requestKey(request: SendRequest): string {
  const canonical = (value: unknown): unknown => {
    if (Array.isArray(value)) {
      return value.map(canonical)
    }
    if (value && typeof value === 'object') {
      return Object.fromEntries(Object.keys(value).sort().map((k) => [k, canonical((value as Record<string, unknown>)[k])]))
    }
    return value
  }
  const sorted = {
    ...request,
    ...(request.attachments ? { attachments: [...request.attachments].sort((a, b) => a.uploadId.localeCompare(b.uploadId)) } : {}),
    ...(request.forward ? { forward: { ...request.forward, parts: [...request.forward.parts].sort() } } : {}),
  }
  return JSON.stringify(canonical(sorted))
}

/** What the drawer would save: nothing until the user changed something, or why it cannot be saved yet. */
export type PendingDraft = { readonly request: SendRequest } | { readonly error: string } | undefined

/** POST /api/drafts's answer: the new draft and its files as its parts (#86). */
export interface SavedView {
  readonly uid: number
  readonly attachments?: readonly SavedPart[]
}

export interface DraftSaverOptions {
  /** How long after the last change to save. */
  readonly delayMs?: number
  /**
   * After a save, the request that now says the same, as the files became
   * parts of the new draft; it then counts as saved, so the change of
   * references alone does not save again.
   */
  readonly onSaved?: (view: SavedView, request: SendRequest) => SendRequest | undefined
}

/** The draft this one replaces is gone, and with it the files this one names as its parts. */
class DraftGoneError extends Error {
  override readonly name = 'DraftGoneError'
}

type FailureWords = Pick<Messages['compose'], 'mailboxFull' | 'draftGone'>

function failure(error: unknown, words: FailureWords): string {
  if (error instanceof DraftGoneError) {
    return words.draftGone
  }
  return error instanceof ApiError && error.code === 'mailbox_full' ? words.mailboxFull : errorMessage(error)
}

/**
 * Keeps the message being written in the Drafts folder (POST /api/drafts):
 * a while after each change, and at once on flush. Every save replaces the
 * draft saved before it, so the folder holds one copy; saves run one at a
 * time, so each knows the draft it replaces.
 */
export function useDraftSaver(pending: PendingDraft, savedUid: number | undefined, options: DraftSaverOptions = {}): DraftSaver {
  const delay = options.delayMs ?? AUTOSAVE_MS
  // Read after each save; a new function each render must not remake save.
  const onSaved = useRef(options.onSaved)
  useEffect(() => {
    onSaved.current = options.onSaved
  })
  const api = useApi()
  const client = useQueryClient()
  const { t } = useI18n()
  // Read when a save fails: a change of language must not remake save, which would flush the draft early.
  const failureWords = useRef<FailureWords>(t.compose)
  useEffect(() => {
    failureWords.current = t.compose
  })
  const [state, setState] = useState<SaveState>({ kind: 'idle' })
  const uid = useRef(savedUid)
  const savedKey = useRef<string | undefined>(undefined)
  // The request last posted, as it was: the form may go before it shows the files as parts of the new draft.
  const postedKey = useRef<string | undefined>(undefined)
  const chain = useRef<Promise<string | undefined>>(Promise.resolve(undefined))
  const closed = useRef(false)
  const key = pending && 'request' in pending ? requestKey(pending.request) : undefined
  // The request each key stands for, as the form built it: posted as it is.
  const requests = useRef(new Map<string, SendRequest>())
  const pendingRequest = pending && 'request' in pending ? pending.request : undefined
  const held = useRef(false)
  const problem = pending && 'error' in pending ? pending.error : undefined
  const latestKey = useRef(key)

  const refresh = useCallback(() => {
    void client.invalidateQueries({ queryKey: ['folders'] })
    void client.invalidateQueries({ queryKey: ['messages', 'drafts'] })
  }, [client])

  const post = useCallback(
    async (request: SendRequest, replaces: number | undefined): Promise<SavedView> => {
      const saveAs = async (old: number) => (await api.send<SavedView>('POST', '/api/drafts', { ...request, replaces: old })).data
      try {
        return await saveAs(replaces ?? 0)
      } catch (error) {
        // The draft was sent or deleted elsewhere: this one is saved as new,
        // unless its files were parts of that draft, which are gone with it.
        const ownFiles = request.forward?.folder === 'drafts' && request.forward.uid === replaces
        if (replaces && error instanceof ApiError && error.status === NOT_FOUND) {
          if (ownFiles) {
            throw new DraftGoneError('the draft it replaces is gone, with the files it names as parts', { cause: error })
          }
          return saveAs(0)
        }
        throw error
      }
    },
    [api],
  )

  const save = useCallback(
    (thisKey: string): Promise<string | undefined> => {
      const run = async (): Promise<string | undefined> => {
        const request = requests.current.get(thisKey)
        if (closed.current || held.current || !request || thisKey === savedKey.current || thisKey === postedKey.current) {
          return undefined
        }
        setState({ kind: 'saving' })
        try {
          const view = await post(request, uid.current)
          uid.current = view.uid
          const same = onSaved.current?.(view, request)
          savedKey.current = same ? requestKey(same) : thisKey
          // The request as posted: the form may go before it shows the files as parts of the new draft.
          postedKey.current = thisKey
          setState({ kind: 'saved' })
          refresh()
          return undefined
        } catch (error) {
          const reason = failure(error, failureWords.current)
          setState({ kind: 'failed', reason })
          return reason
        }
      }
      chain.current = chain.current.then(run)
      return chain.current
    },
    [post, refresh],
  )

  useEffect(() => {
    latestKey.current = key
    if (key === undefined || pendingRequest === undefined) {
      return undefined
    }
    if (!requests.current.has(key)) {
      requests.current = new Map([[key, pendingRequest]])
    }
    const timer = setTimeout(() => void save(key), delay)
    return () => clearTimeout(timer)
  }, [key, pendingRequest, save, delay])

  // Changes still waiting for their timer are saved when the form goes away.
  useEffect(
    () => () => {
      if (latestKey.current !== undefined) {
        void save(latestKey.current)
      }
    },
    [save],
  )

  const flush = useCallback(async (): Promise<string | undefined> => {
    if (problem !== undefined) {
      return problem
    }
    return key === undefined ? chain.current : save(key)
  }, [key, problem, save])

  const discard = useCallback(async (): Promise<void> => {
    closed.current = true
    await chain.current
    const saved = uid.current
    if (saved === undefined) {
      return
    }
    try {
      await api.send('DELETE', `/api/drafts/${saved}`)
    } catch (error) {
      if (!(error instanceof ApiError && error.status === NOT_FOUND)) {
        // The draft is still there: keep saving it.
        closed.current = false
        throw error
      }
    }
    uid.current = undefined
    refresh()
  }, [api, refresh])

  const hold = useCallback(async (): Promise<void> => {
    held.current = true
    await chain.current
  }, [])
  const release = useCallback(() => {
    held.current = false
  }, [])

  const shown: SaveState = problem !== undefined ? { kind: 'waiting', reason: problem } : state
  return { state: shown, flush, discard, hold, release }
}
