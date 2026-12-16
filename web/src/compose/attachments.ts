import { en, type Messages } from '../i18n/messages'

/** Files sent with a message (#18): what the drawer holds, and the API's limits checked here first. */

/** backend/internal/outbound/attachments.go */
export const MAX_ATTACHMENTS = 20
export const MAX_ATTACHMENT_BYTES = 25 * 1024 * 1024
const MB = 1024 * 1024

/** The extensions SES refuses to send. */
const BLOCKED = new Set(
  `ade adp app asp bas bat cer chm cmd com cpl crt csh der exe fxp gadget hlp hta inf ins isp its js jse ksh lib lnk
  mad maf mag mam maq mar mas mat mau mav maw mda mdb mde mdt mdw mdz msc msh msh1 msh2 mshxml msh1xml msh2xml msi
  msp mst ops pcd pif plg prf prg reg scf scr sct shb shs sys ps1 ps1xml ps2 ps2xml psc1 psc2 tmp url vb vbe vbs vps
  vsmacros vss vst vsw vxd ws wsc wsf wsh xnk`.split(/\s+/),
)

export type UploadState = 'uploading' | 'ready' | 'failed'

/** A file the user attached: uploading to the mail bucket, or one of a forwarded message's parts. */
export type FileSource =
  | { readonly kind: 'upload'; readonly state: UploadState; readonly progress: number; readonly uploadId?: string; readonly error?: string }
  | { readonly kind: 'forward'; readonly part: string }

export interface AttachedFile {
  readonly key: string
  readonly filename: string
  readonly contentType: string
  readonly size: number
  readonly source: FileSource
}

/** The message a forward takes its files from. */
export interface ForwardOf {
  readonly folder: string
  readonly uid: number
}

export interface AttachmentFields {
  readonly attachments?: readonly { uploadId: string; filename: string; contentType: string }[]
  readonly forward?: { folder: string; uid: number; parts: readonly string[] }
}

function extension(name: string): string {
  const dot = name.lastIndexOf('.')
  return dot < 0 ? '' : name.slice(dot + 1).toLowerCase()
}

/** Why some of the files cannot join those attached, or undefined when all can. */
export function checkNewFiles(
  attached: readonly AttachedFile[],
  files: readonly File[],
  words: Messages['compose'] = en.compose,
): { error: string | undefined } {
  const blocked = files.find((f) => BLOCKED.has(extension(f.name)))
  if (blocked) {
    return { error: words.blockedType(extension(blocked.name), blocked.name) }
  }
  const empty = files.find((f) => f.size === 0)
  if (empty) {
    return { error: words.emptyFile(empty.name) }
  }
  if (attached.length + files.length > MAX_ATTACHMENTS) {
    return { error: words.tooManyFiles(MAX_ATTACHMENTS) }
  }
  const total = [...attached.map((f) => f.size), ...files.map((f) => f.size)].reduce((a, b) => a + b, 0)
  if (total > MAX_ATTACHMENT_BYTES) {
    return { error: words.filesTooLarge(MAX_ATTACHMENT_BYTES / MB) }
  }
  return { error: undefined }
}

/** The send request's fields for the files: uploads by ID, a forward's by part. */
export function attachmentsOf(files: readonly AttachedFile[], forwardOf: ForwardOf | undefined): AttachmentFields {
  const attachments = files.flatMap((f) =>
    f.source.kind === 'upload' && f.source.uploadId ? [{ uploadId: f.source.uploadId, filename: f.filename, contentType: f.contentType }] : [],
  )
  const parts = files.flatMap((f) => (f.source.kind === 'forward' ? [f.source.part] : []))
  return {
    ...(attachments.length > 0 ? { attachments } : {}),
    ...(parts.length > 0 && forwardOf ? { forward: { ...forwardOf, parts } } : {}),
  }
}

/** A media type the API takes: the browser's, or a generic one, also for types that hold parts (an .eml). */
export function mediaType(file: File): string {
  const type = file.type.toLowerCase()
  const plain = /^[a-z0-9!#$&^_.+-]{1,127}\/[a-z0-9!#$&^_.+-]{1,127}$/.test(type)
  return plain && !/^(multipart|message)\//.test(type) ? type : 'application/octet-stream'
}

/** A file of a saved draft, as POST /api/drafts answers it (#86), with the ref it came from. */
export interface SavedPart {
  readonly part: string
  readonly filename?: string
  readonly contentType: string
  readonly size: number
  /** "upload:<id>" or "part:<folder>/<uid>/<path>", as the request named it. */
  readonly from?: string
}

/** The folder of saved drafts, which a draft's own files are parts of. */
const DRAFTS_FOLDER = 'drafts'

/** The ref the API gives a file of a request, to match it to the saved part it became. */
function refOf(file: AttachedFile, posted: AttachmentFields): string | undefined {
  if (file.source.kind === 'upload') {
    return file.source.uploadId ? `upload:${file.source.uploadId}` : undefined
  }
  const forward = posted.forward
  return forward ? `part:${forward.folder}/${forward.uid}/${file.source.part}` : undefined
}

/**
 * After a save, the files the posted request kept are parts of the new draft:
 * the next save and the send name them so, instead of uploading them again
 * (#86). Files are matched exactly, by the ref each saved part came from; a
 * file added or finished uploading since the request was posted stays as it
 * is, and one removed since is simply not there. Undefined when the answer
 * cannot be matched: the list is then left alone.
 */
export function rebaseFiles(
  files: readonly AttachedFile[],
  forwardOf: ForwardOf | undefined,
  posted: AttachmentFields,
  uid: number,
  saved: readonly SavedPart[],
): { files: readonly AttachedFile[]; forwardOf: ForwardOf | undefined } | undefined {
  if (saved.length === 0) {
    // The draft holds no files: none of the request's parts are left to name.
    return files.some((f) => f.source.kind === 'forward') ? undefined : { files, forwardOf }
  }
  const parts = new Map<string, string>()
  for (const s of saved) {
    if (!s.from || parts.has(s.from)) {
      return undefined
    }
    parts.set(s.from, s.part)
  }
  const rebased = files.map((f) => {
    const ref = refOf(f, posted)
    const part = ref === undefined ? undefined : parts.get(ref)
    return part === undefined ? f : { ...f, source: { kind: 'forward', part } as const }
  })
  // Every forwarded file must now be a part of the new draft: the old source is gone.
  const stale = rebased.some((f, i) => f.source.kind === 'forward' && f === files[i])
  return stale ? undefined : { files: rebased, forwardOf: { folder: DRAFTS_FOLDER, uid } }
}

/** The request a save now stands for: the posted one, its files as the new draft's parts. */
export function savedRequestOf<T extends AttachmentFields>(posted: T, uid: number, saved: readonly SavedPart[]): T {
  const { attachments: _uploads, forward: _parts, ...rest } = posted
  return (saved.length > 0 ? { ...rest, forward: { folder: DRAFTS_FOLDER, uid, parts: saved.map((s) => s.part) } } : rest) as T
}
