import { useEffect, useRef, useState } from 'react'
import { useApi } from '../api/ApiContext'
import { errorMessage } from '../api/client'
import { putFile, type UploadTicket } from '../api/upload'
import { type AttachedFile, checkNewFiles, mediaType, type ForwardOf, rebaseFiles, type SavedPart, type AttachmentFields } from './attachments'
import { useI18n } from '../i18n/useI18n'
import type { Messages } from '../i18n/messages'

export interface Attachments {
  readonly files: readonly AttachedFile[]
  /** The message the forwarded files are parts of: the original, or the last saved draft (#86). */
  readonly forwardOf: ForwardOf | undefined
  /**
   * After a draft save, makes the files the posted request kept parts of the
   * new draft; says whether it could, as the answer matched the request.
   */
  readonly rebase: (uid: number, posted: AttachmentFields, saved: readonly SavedPart[]) => boolean
  /** The files and their source as they are now, between renders: what a send must name. */
  readonly latest: () => { files: readonly AttachedFile[]; forwardOf: ForwardOf | undefined }
  /** Checks the files, then uploads each; a file that cannot go says why in problem. */
  readonly add: (files: readonly File[]) => void
  /** Takes a file off the message, stopping its upload. */
  readonly remove: (key: string) => void
  /** Uploads a file that failed again. */
  readonly retry: (key: string) => void
  readonly uploading: boolean
  readonly failed: boolean
  readonly problem: string | undefined
}

const UPLOAD_WORDS = { UploadRefused: 'uploadRefused', UploadOffline: 'uploadOffline', UploadSlow: 'uploadSlow' } as const

/** Why a file did not upload, in the reader's language where the app knows why. */
function uploadFailure(error: unknown, words: Messages['compose']): string {
  const name = error instanceof Error ? error.name : ''
  if (Object.hasOwn(UPLOAD_WORDS, name)) {
    return words[UPLOAD_WORDS[name as keyof typeof UPLOAD_WORDS]]
  }
  return error instanceof Error ? error.message : errorMessage(error)
}

type UploadChange =
  | { state: 'ready'; uploadId: string }
  | { state: 'failed'; error: string }
  | { state: 'uploading'; progress: number }
  | { progress: number }

/** The files of the message being written (#18); a forward starts with the original's. */
export function useAttachments(initial: readonly AttachedFile[] = [], initialForwardOf?: ForwardOf): Attachments {
  const api = useApi()
  const { t } = useI18n()
  const [files, setFiles] = useState<readonly AttachedFile[]>(initial)
  const [forwardOf, setForwardOf] = useState<ForwardOf | undefined>(initialForwardOf)
  const currentForwardOf = useRef<ForwardOf | undefined>(initialForwardOf)
  const [problem, setProblem] = useState<string | undefined>()
  const uploads = useRef(new Map<string, AbortController>())
  // The list as it is now, for checks between renders: two picks in a row both count.
  const current = useRef<readonly AttachedFile[]>(initial)
  // The picked files, kept to upload again after a failure.
  const picked = useRef(new Map<string, File>())

  function update(next: (list: readonly AttachedFile[]) => readonly AttachedFile[]): void {
    current.current = next(current.current)
    setFiles(current.current)
  }

  // Uploads still running stop when the drawer goes; the bucket deletes what arrived in a day.
  useEffect(() => {
    const running = uploads.current
    return () => running.forEach((controller) => controller.abort())
  }, [])

  function change(key: string, upload: UploadChange): void {
    update((list) => list.map((f) => (f.key === key && f.source.kind === 'upload' ? { ...f, source: { ...f.source, ...upload } } : f)))
  }

  async function upload(key: string, file: File): Promise<void> {
    const controller = new AbortController()
    uploads.current.set(key, controller)
    try {
      const body = { filename: file.name, contentType: mediaType(file), size: file.size }
      const ticket = (await api.send<UploadTicket>('POST', '/api/uploads', body)).data
      // putFile refuses a signal already aborted, as when the file was removed during the POST.
      await putFile(ticket, file, (progress) => change(key, { progress }), controller.signal)
      change(key, { state: 'ready', uploadId: ticket.id })
      picked.current.delete(key)
    } catch (error) {
      if (!controller.signal.aborted) {
        change(key, { state: 'failed', error: uploadFailure(error, t.compose) })
      }
    } finally {
      uploads.current.delete(key)
    }
  }

  function add(list: readonly File[]): void {
    const { error } = checkNewFiles(current.current, list, t.compose)
    setProblem(error)
    if (error) {
      return
    }
    const added: AttachedFile[] = list.map((file) => ({
      key: crypto.randomUUID(),
      filename: file.name,
      contentType: mediaType(file),
      size: file.size,
      source: { kind: 'upload', state: 'uploading', progress: 0 },
    }))
    update((current) => [...current, ...added])
    added.forEach((a, i) => {
      picked.current.set(a.key, list[i] as File)
      void upload(a.key, list[i] as File)
    })
  }

  function remove(key: string): void {
    uploads.current.get(key)?.abort()
    picked.current.delete(key)
    setProblem(undefined)
    update((list) => list.filter((f) => f.key !== key))
  }

  function retry(key: string): void {
    const file = picked.current.get(key)
    if (file) {
      change(key, { state: 'uploading', progress: 0 })
      void upload(key, file)
    }
  }

  function rebase(uid: number, posted: AttachmentFields, saved: readonly SavedPart[]): boolean {
    const rebased = rebaseFiles(current.current, currentForwardOf.current, posted, uid, saved)
    if (rebased) {
      current.current = rebased.files
      currentForwardOf.current = rebased.forwardOf
      setFiles(rebased.files)
      setForwardOf(rebased.forwardOf)
    }
    return rebased !== undefined
  }

  const latest = () => ({ files: current.current, forwardOf: currentForwardOf.current })

  const state = (s: string) => files.some((f) => f.source.kind === 'upload' && f.source.state === s)
  return { files, forwardOf, rebase, latest, add, remove, retry, uploading: state('uploading'), failed: state('failed'), problem }
}
