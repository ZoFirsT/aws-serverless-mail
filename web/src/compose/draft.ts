import type { Attachment, MessageDetail, MessageSummary } from '../api/types'
import { type Address, formatFullDate } from '../mail/format'
import { splitAttachments } from '../mail/inlineImages'
import { en, type Messages } from '../i18n/messages'
import type { AttachedFile, AttachmentFields, ForwardOf } from './attachments'

type ComposeWords = Messages['compose']

/** A draft is one saved before, opened again from the Drafts folder. */
export type DraftKind = 'new' | 'reply' | 'forward' | 'draft'

/** What the compose form holds: address lists as the user types them. */
export interface Draft {
  readonly kind: DraftKind
  readonly to: string
  readonly cc: string
  readonly bcc: string
  readonly subject: string
  readonly text: string
  /** The message as HTML, once it was written in the editor; the text says the same. */
  readonly html?: string
  /** A reply's original recipients, lower case: a reply goes out from the one that is mine. */
  readonly receivedAs?: readonly string[]
  /** A reply's thread headers, with angle brackets. */
  readonly inReplyTo?: string
  readonly references?: readonly string[]
  /** The UID of the saved draft this one replaces in the Drafts folder, once saved. */
  readonly savedUid?: number
  /** A saved draft's sender, chosen when it was written. */
  readonly from?: string
  /** A forward's files: the original's attachments, which the user may take off (#18). */
  readonly attachments?: readonly AttachedFile[]
  readonly forwardOf?: ForwardOf
}

export interface SendAddress {
  readonly name?: string
  readonly address: string
}

/** The body of POST /api/send (backend/internal/api/send.go). */
export interface SendRequest extends AttachmentFields {
  readonly from: SendAddress
  readonly to: readonly SendAddress[]
  readonly cc: readonly SendAddress[]
  readonly bcc: readonly SendAddress[]
  readonly subject: string
  readonly text: string
  readonly html?: string
  readonly inReplyTo?: string
  readonly references?: readonly string[]
}

/** The API's limits (backend/internal/outbound/message.go), checked here first. */
const MAX_RECIPIENTS = 50
const MAX_REFERENCES = 50
const MAX_SUBJECT_CHARS = 250
const MAX_SUBJECT_BYTES = 998
const MAX_NAME_CHARS = 64
const MAX_BODY_BYTES = 1 << 20
const MAX_LOCAL_BYTES = 64
const MAX_ADDRESS_BYTES = 254
/** An ASCII local part of dot-separated atoms, without '#'. */
const LOCAL = /^[A-Za-z0-9!$%&'*+/=?^_`{|}~-]+(?:\.[A-Za-z0-9!$%&'*+/=?^_`{|}~-]+)*$/
/** A domain's label in any script; the API turns it into ASCII (punycode). */
const LABEL = /^[\p{L}\p{N}](?:[\p{L}\p{M}\p{N}-]{0,61}[\p{L}\p{M}\p{N}])?$/u
const MESSAGE_ID = /^<[A-Za-z0-9!#$%&'*+/=?^_`{|}~.-]{1,200}@[A-Za-z0-9!#$%&'*+/=?^_`{|}~.-]{1,200}>$/
/** Control characters and bidirectional overrides, which the API refuses in headers. */
const HIDDEN = /[\p{Cc}\u202A-\u202E\u2066-\u2069]/u
const HIDDEN_ALL = /[\p{Cc}\u202A-\u202E\u2066-\u2069]+/gu
const NAMED = /^"?([^"<]*?)"?\s*<([^<>]+)>$/
const REPLY_PREFIX = /^(?:\s*re:\s*)+/i
const FORWARD_PREFIX = /^(?:\s*fwd?:\s*)+/i

/** The line that starts a signature, so mail clients can tell it from the message (RFC 3676). */
const SIGNATURE_DELIMITER = '-- '

/** The draft with my signature under where I write, above any quoted or forwarded text. */
export function withSignature(draft: Draft, signature: string | undefined): Draft {
  // A saved draft got its signature when it was first written.
  if (!signature?.trim() || draft.kind === 'draft') {
    return draft
  }
  return { ...draft, text: `\n\n${SIGNATURE_DELIMITER}\n${signature}${draft.text}` }
}

export function newDraft(): Draft {
  return { kind: 'new', to: '', cc: '', bcc: '', subject: '', text: '' }
}

function isAddress(address: string): boolean {
  const at = address.lastIndexOf('@')
  const local = address.slice(0, at)
  const labels = address.slice(at + 1).split('.')
  return (
    at > 0 &&
    address.length <= MAX_ADDRESS_BYTES &&
    local.length <= MAX_LOCAL_BYTES &&
    LOCAL.test(local) &&
    labels.length >= 2 &&
    labels.every((l) => LABEL.test(l))
  )
}

/** An address as recipients see it: with the name, when there is one. */
export function senderLabel(address: string, name?: string): string {
  return name ? `${name} <${address}>` : address
}

/** Why a name cannot go with an address, if it cannot. */
export function nameProblem(name: string, words: ComposeWords): string | undefined {
  if ([...name].length > MAX_NAME_CHARS) {
    return words.nameTooLong(MAX_NAME_CHARS, name)
  }
  if (HIDDEN.test(name) || name.includes('=?')) {
    return words.nameHidden(name)
  }
  return undefined
}

/** Splits a typed list on commas, semicolons and lines outside double quotes. */
function entries(text: string): string[] {
  const out: string[] = []
  let current = ''
  let quoted = false
  for (const ch of text) {
    if (ch === '"') {
      quoted = !quoted
    }
    if (!quoted && (ch === ',' || ch === ';' || ch === '\n')) {
      out.push(current)
      current = ''
    } else {
      current += ch
    }
  }
  out.push(current)
  return out.map((e) => e.trim()).filter((e) => e !== '')
}

/** Reads a typed list: commas, semicolons or lines between entries, "Name <address>" allowed. */
export function parseAddresses(text: string): { addresses: SendAddress[]; invalid: string[] } {
  const addresses: SendAddress[] = []
  const invalid: string[] = []
  for (const entry of entries(text)) {
    const named = NAMED.exec(entry)
    const address = (named?.[2] ?? entry).trim().toLowerCase()
    const name = named?.[1]?.trim()
    if (!isAddress(address)) {
      invalid.push(entry)
    } else {
      addresses.push(name ? { name, address } : { address })
    }
  }
  return { addresses, invalid }
}

/** A name from a received message, made sendable: hidden characters out, at most 64 characters. */
function cleanName(name: string | undefined): string {
  if (!name || name.includes('=?')) {
    return ''
  }
  return [...name.replace(HIDDEN_ALL, ' ').replace(/"/g, "'").trim()].slice(0, MAX_NAME_CHARS).join('').trim()
}

function formatAddress(a: Address): string {
  const name = cleanName(a.name)
  if (!name) {
    return a.email
  }
  return /[,;<>]/.test(name) ? `"${name}" <${a.email}>` : `${name} <${a.email}>`
}

/** A subject from a received message, made sendable: one line, at most 250 characters. */
function cleanSubject(subject: string): string {
  return [...subject.replace(HIDDEN_ALL, ' ').trim()].slice(0, MAX_SUBJECT_CHARS).join('')
}

/** Text from a received message with one kind of line break. */
function lines(text: string): string {
  return text.replace(/\r\n?/g, '\n')
}

function bracket(id: string): string {
  return `<${id.replace(/^<|>$/g, '')}>`
}

function prefixed(prefix: string, pattern: RegExp, subject: string): string {
  return cleanSubject(`${prefix} ${subject.replace(pattern, '')}`)
}

/**
 * In-Reply-To and References, keeping only IDs the API accepts; a parent
 * whose own ID it would refuse gets an unthreaded reply rather than none.
 */
function threadOf(messageId: string | undefined, references: readonly string[] | undefined) {
  const parent = messageId ? bracket(messageId) : ''
  if (!MESSAGE_ID.test(parent)) {
    return {}
  }
  const refs = [...(references ?? []).map(bracket).filter((r) => MESSAGE_ID.test(r)), parent].slice(-MAX_REFERENCES)
  return { inReplyTo: parent, references: refs }
}

/**
 * A reply to the sender (Reply-To if set), or to everyone but me; it quotes the
 * text and joins the thread. `mine` is every address I may send as: my mailbox
 * and the aliases that forward to it.
 */
/** A reply; its quote line is in the writer's language (words), its date in their locale. */
export function replyDraft(
  detail: MessageDetail,
  mine: readonly string[],
  all: boolean,
  words: ComposeWords = en.compose,
  locale?: string,
): Draft {
  const { message, body } = detail
  const self = new Set(mine.map((a) => a.toLowerCase()))
  const fromMe = message.from.every((a) => self.has(a.email.toLowerCase()))
  // A reply to one's own message goes to its recipients again.
  const recipients = body?.replyTo?.length ? body.replyTo : fromMe ? message.to : message.from
  const to = recipients.map(formatAddress).join(', ')
  let cc = ''
  if (all) {
    const skip = new Set([...self, ...recipients.map((a) => a.email.toLowerCase())])
    const others: Address[] = []
    for (const a of [...message.to, ...(body?.cc ?? [])]) {
      const email = a.email.toLowerCase()
      if (!skip.has(email)) {
        skip.add(email)
        others.push(a)
      }
    }
    cc = others.map(formatAddress).join(', ')
  }
  const author = message.from[0]
  const quoted = body?.text
    ? `\n\n${words.wrote(formatFullDate(body.date ?? message.internalDate, locale), cleanName(author?.name) || author?.email || words.someone)}\n` +
      lines(body.text)
        .replace(/\n+$/, '')
        .split('\n')
        .map((line) => `> ${line}`)
        .join('\n')
    : ''
  const thread = threadOf(body?.messageId, body?.references)
  const receivedAs = [...message.to, ...(body?.cc ?? [])].map((a) => a.email.toLowerCase())
  return { kind: 'reply', to, cc, bcc: '', subject: prefixed('Re:', REPLY_PREFIX, message.subject), text: quoted, receivedAs, ...thread }
}

/** A forward: the original's headers and text below the user's own; no thread. */
export function forwardDraft(detail: MessageDetail, words: ComposeWords = en.compose, locale?: string): Draft {
  const { message, body } = detail
  const header = [
    words.forwarded,
    `${words.headerFrom}: ${message.from.map(formatAddress).join(', ')}`,
    `${words.headerDate}: ${formatFullDate(body?.date ?? message.internalDate, locale)}`,
    `${words.headerSubject}: ${cleanSubject(message.subject)}`,
    `${words.headerTo}: ${message.to.map(formatAddress).join(', ')}`,
  ].join('\n')
  // An image the original shows in its text belongs to its layout, which a forward does not keep.
  const { files } = splitAttachments(body ?? {})
  return {
    kind: 'forward',
    to: '',
    cc: '',
    bcc: '',
    subject: prefixed('Fwd:', FORWARD_PREFIX, message.subject),
    text: `\n\n${header}\n\n${lines(body?.text ?? '')}`,
    ...(files.length > 0
      ? {
          attachments: files.map((a) => ({
            key: `part-${a.part}`,
            filename: a.filename || 'attachment',
            contentType: a.contentType,
            size: a.size,
            source: { kind: 'forward', part: a.part } as const,
          })),
          forwardOf: { folder: message.folder, uid: message.uid },
        }
      : {}),
  }
}

/** A flag the API keeps on the drafts I saved, and not on mail moved to Drafts. */
const DRAFT_FLAG = '\\Draft'

export function isSavedDraft(message: Pick<MessageSummary, 'flags'>): boolean {
  return message.flags.includes(DRAFT_FLAG)
}

/** A draft saved in the Drafts folder, opened to go on writing it. */
export function savedDraft(detail: MessageDetail): Draft {
  const { message, body } = detail
  const list = (addresses: readonly Address[] | undefined) => (addresses ?? []).map(formatAddress).join(', ')
  const parent = body?.inReplyTo?.[0] ? bracket(body.inReplyTo[0]) : ''
  const thread = MESSAGE_ID.test(parent)
    ? { inReplyTo: parent, references: (body?.references ?? []).map(bracket).filter((r) => MESSAGE_ID.test(r)).slice(-MAX_REFERENCES) }
    : {}
  return {
    kind: 'draft',
    savedUid: message.uid,
    from: message.from[0]?.email.toLowerCase(),
    to: list(body?.to ?? message.to),
    cc: list(body?.cc),
    bcc: list(body?.bcc),
    subject: cleanSubject(body?.subject ?? message.subject),
    text: lines(body?.text ?? ''),
    ...(body?.html ? { html: body.html } : {}),
    ...thread,
    ...draftFiles(message.folder, message.uid, body?.attachments ?? []),
  }
}

/** A saved draft's files, as parts of it: the next save and the send name them so (#86). */
function draftFiles(folder: string, uid: number, attachments: readonly Attachment[]): Pick<Draft, 'attachments' | 'forwardOf'> {
  // Inline images are left out: the editor does not write them, so a draft saved here has none.
  const files = attachments.filter((a) => !a.inline)
  if (files.length === 0) {
    return {}
  }
  return {
    attachments: files.map((a) => ({
      key: `part-${a.part}`,
      filename: a.filename || 'attachment',
      contentType: a.contentType,
      size: a.size,
      source: { kind: 'forward', part: a.part } as const,
    })),
    forwardOf: { folder, uid },
  }
}

/** The request to send a draft from me, or what to fix first. */
export function toSendRequest(draft: Draft, me: SendAddress, words: ComposeWords = en.compose): { request: SendRequest } | { error: string } {
  return checkedRequest(draft, me, true, words)
}

/** The request to save a draft from me: as to send it, but it may have no recipients yet. */
export function toDraftRequest(draft: Draft, me: SendAddress, words: ComposeWords = en.compose): { request: SendRequest } | { error: string } {
  return checkedRequest(draft, me, false, words)
}

function checkedRequest(draft: Draft, me: SendAddress, toSend: boolean, words: ComposeWords): { request: SendRequest } | { error: string } {
  const lists = [draft.to, draft.cc, draft.bcc].map(parseAddresses)
  const invalid = lists.flatMap((l) => l.invalid)
  if (invalid.length > 0) {
    return { error: words.notAnAddress(invalid.join(', ')) }
  }
  const [to, cc, bcc] = lists.map((l) => l.addresses) as [SendAddress[], SendAddress[], SendAddress[]]
  const count = new Set([...to, ...cc, ...bcc].map((a) => a.address)).size
  if (count === 0 && toSend) {
    return { error: words.addRecipient }
  }
  if (count > MAX_RECIPIENTS) {
    return { error: words.tooManyRecipients(MAX_RECIPIENTS) }
  }
  const badName = [...to, ...cc, ...bcc].map((a) => (a.name ? nameProblem(a.name, words) : undefined)).find(Boolean)
  if (badName) {
    return { error: badName }
  }
  const bytes = new TextEncoder()
  if ([...draft.subject].length > MAX_SUBJECT_CHARS || bytes.encode(draft.subject).length > MAX_SUBJECT_BYTES) {
    return { error: words.subjectTooLong(MAX_SUBJECT_CHARS) }
  }
  if (HIDDEN.test(draft.subject)) {
    return { error: words.subjectHidden }
  }
  // An empty message goes as empty text, without an empty HTML part.
  const html = draft.html && draft.text.trim() ? { html: draft.html } : {}
  if (bytes.encode(draft.text).length + bytes.encode(html.html ?? '').length > MAX_BODY_BYTES) {
    return { error: words.bodyTooLong }
  }
  const thread = draft.inReplyTo ? { inReplyTo: draft.inReplyTo, references: draft.references ?? [] } : {}
  return { request: { from: me, to, cc, bcc, subject: draft.subject, text: draft.text, ...html, ...thread } }
}
