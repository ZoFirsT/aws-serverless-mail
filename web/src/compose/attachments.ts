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
export function checkNewFiles(attached: readonly AttachedFile[], files: readonly File[]): { error: string | undefined } {
  const blocked = files.find((f) => BLOCKED.has(extension(f.name)))
  if (blocked) {
    return { error: `Files of type .${extension(blocked.name)} cannot be sent: ${blocked.name}` }
  }
  const empty = files.find((f) => f.size === 0)
  if (empty) {
    return { error: `${empty.name} is empty.` }
  }
  if (attached.length + files.length > MAX_ATTACHMENTS) {
    return { error: `A message can carry at most ${MAX_ATTACHMENTS} files.` }
  }
  const total = [...attached.map((f) => f.size), ...files.map((f) => f.size)].reduce((a, b) => a + b, 0)
  if (total > MAX_ATTACHMENT_BYTES) {
    return { error: `Files can be at most ${MAX_ATTACHMENT_BYTES / MB} MB together.` }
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

export function formatFileSize(bytes: number): string {
  if (bytes < 1024) {
    return `${bytes} B`
  }
  return bytes < MB ? `${Math.round(bytes / 1024)} KB` : `${(bytes / MB).toFixed(1)} MB`
}
