import { useEffect, useRef, useState } from 'react'
import { useApi } from '../api/ApiContext'
import { errorMessage } from '../api/client'
import { putFile, type UploadTicket } from '../api/upload'
import { type AttachedFile, checkNewFiles, mediaType } from './attachments'

export interface Attachments {
  readonly files: readonly AttachedFile[]
  /** Checks the files, then uploads each; a file that cannot go says why in problem. */
  readonly add: (files: readonly File[]) => void
  /** Takes a file off the message, stopping its upload. */
  readonly remove: (key: string) => void
  readonly uploading: boolean
  readonly failed: boolean
  readonly problem: string | undefined
}

type UploadChange = { state: 'ready'; uploadId: string } | { state: 'failed'; error: string } | { progress: number }

/** The files of the message being written (#18); a forward starts with the original's. */
export function useAttachments(initial: readonly AttachedFile[] = []): Attachments {
  const api = useApi()
  const [files, setFiles] = useState<readonly AttachedFile[]>(initial)
  const [problem, setProblem] = useState<string | undefined>()
  const uploads = useRef(new Map<string, AbortController>())

  // Uploads still running stop when the drawer goes; the bucket deletes what arrived in a day.
  useEffect(() => {
    const running = uploads.current
    return () => running.forEach((controller) => controller.abort())
  }, [])

  function change(key: string, update: UploadChange): void {
    setFiles((current) =>
      current.map((f) => (f.key === key && f.source.kind === 'upload' ? { ...f, source: { ...f.source, ...update } } : f)),
    )
  }

  async function upload(key: string, file: File): Promise<void> {
    const controller = new AbortController()
    uploads.current.set(key, controller)
    try {
      const body = { filename: file.name, contentType: mediaType(file), size: file.size }
      const ticket = (await api.send<UploadTicket>('POST', '/api/uploads', body)).data
      await putFile(ticket, file, (progress) => change(key, { progress }), controller.signal)
      change(key, { state: 'ready', uploadId: ticket.id })
    } catch (error) {
      if (!controller.signal.aborted) {
        change(key, { state: 'failed', error: error instanceof Error ? error.message : errorMessage(error) })
      }
    } finally {
      uploads.current.delete(key)
    }
  }

  function add(list: readonly File[]): void {
    const { error } = checkNewFiles(files, list)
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
    setFiles((current) => [...current, ...added])
    added.forEach((a, i) => void upload(a.key, list[i] as File))
  }

  function remove(key: string): void {
    uploads.current.get(key)?.abort()
    setProblem(undefined)
    setFiles((current) => current.filter((f) => f.key !== key))
  }

  const state = (s: string) => files.some((f) => f.source.kind === 'upload' && f.source.state === s)
  return { files, add, remove, uploading: state('uploading'), failed: state('failed'), problem }
}
