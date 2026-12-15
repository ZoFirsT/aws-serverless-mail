import type { MessageDetail } from '../api/types'
import { type Address, formatFullDate } from '../mail/format'

/** What the compose form holds: address lists as the user types them. */
export interface Draft {
  readonly to: string
  readonly cc: string
  readonly bcc: string
  readonly subject: string
  readonly text: string
  /** A reply's thread headers, with angle brackets. */
  readonly inReplyTo?: string
  readonly references?: readonly string[]
}

export interface SendAddress {
  readonly name?: string
  readonly address: string
}

/** The body of POST /api/send (backend/internal/api/send.go). */
export interface SendRequest {
  readonly from: SendAddress
  readonly to: readonly SendAddress[]
  readonly cc: readonly SendAddress[]
  readonly bcc: readonly SendAddress[]
  readonly subject: string
  readonly text: string
  readonly inReplyTo?: string
  readonly references?: readonly string[]
}

/** The API's caps: recipients in all, and references in a thread. */
const MAX_RECIPIENTS = 50
const MAX_REFERENCES = 50
/** An ASCII address SES can send to, as the API checks it. */
const ADDRESS = /^[A-Za-z0-9!$%&'*+/=?^_`{|}~.-]+@[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)+$/
const NAMED = /^\s*"?([^"<]*?)"?\s*<([^<>]+)>\s*$/
const REPLY_PREFIX = /^\s*re:\s*/i
const FORWARD_PREFIX = /^\s*fwd?:\s*/i

export function newDraft(): Draft {
  return { to: '', cc: '', bcc: '', subject: '', text: '' }
}

/** Reads a typed list: commas, semicolons or lines between entries, "Name <address>" allowed. */
export function parseAddresses(text: string): { addresses: SendAddress[]; invalid: string[] } {
  const addresses: SendAddress[] = []
  const invalid: string[] = []
  for (const part of text.split(/[,;\n]/)) {
    const entry = part.trim()
    if (entry === '') {
      continue
    }
    const named = NAMED.exec(entry)
    const address = (named ? named[2]! : entry).trim().toLowerCase()
    const name = named?.[1]?.trim()
    if (!ADDRESS.test(address)) {
      invalid.push(entry)
    } else {
      addresses.push(name ? { name, address } : { address })
    }
  }
  return { addresses, invalid }
}

function formatAddress(a: Address): string {
  return a.name ? `${a.name} <${a.email}>` : a.email
}

function bracket(id: string): string {
  return `<${id.replace(/^<|>$/g, '')}>`
}

function prefixed(prefix: string, pattern: RegExp, subject: string): string {
  return `${prefix} ${subject.replace(pattern, '')}`
}

/** A reply to the sender (Reply-To if set), or to everyone but me; it quotes the text and joins the thread. */
export function replyDraft(detail: MessageDetail, me: string, all: boolean): Draft {
  const { message, body } = detail
  const self = me.toLowerCase()
  const recipients = body?.replyTo?.length ? body.replyTo : message.from
  const to = recipients.map(formatAddress).join(', ')
  let cc = ''
  if (all) {
    const skip = new Set([self, ...recipients.map((a) => a.email.toLowerCase())])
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
    ? `\n\nOn ${formatFullDate(body.date ?? message.internalDate)}, ${author?.name || author?.email || 'someone'} wrote:\n` +
      body.text
        .replace(/\n+$/, '')
        .split('\n')
        .map((line) => `> ${line}`)
        .join('\n')
    : ''
  const thread = body?.messageId
    ? {
        inReplyTo: bracket(body.messageId),
        references: [...(body.references ?? []), body.messageId].map(bracket).slice(-MAX_REFERENCES),
      }
    : {}
  return { to, cc, bcc: '', subject: prefixed('Re:', REPLY_PREFIX, message.subject), text: quoted, ...thread }
}

/** A forward: the original's headers and text below the user's own; no thread. */
export function forwardDraft(detail: MessageDetail): Draft {
  const { message, body } = detail
  const header = [
    '---------- Forwarded message ----------',
    `From: ${message.from.map(formatAddress).join(', ')}`,
    `Date: ${formatFullDate(body?.date ?? message.internalDate)}`,
    `Subject: ${message.subject}`,
    `To: ${message.to.map(formatAddress).join(', ')}`,
  ].join('\n')
  return {
    to: '',
    cc: '',
    bcc: '',
    subject: prefixed('Fwd:', FORWARD_PREFIX, message.subject),
    text: `\n\n${header}\n\n${body?.text ?? ''}`,
  }
}

/** The request to send a draft from me, or what to fix first. */
export function toSendRequest(draft: Draft, me: string): { request: SendRequest } | { error: string } {
  const lists = [draft.to, draft.cc, draft.bcc].map(parseAddresses)
  const invalid = lists.flatMap((l) => l.invalid)
  if (invalid.length > 0) {
    return { error: `Not an address: ${invalid.join(', ')}` }
  }
  const [to, cc, bcc] = lists.map((l) => l.addresses) as [SendAddress[], SendAddress[], SendAddress[]]
  const count = new Set([...to, ...cc, ...bcc].map((a) => a.address)).size
  if (count === 0) {
    return { error: 'Add at least one recipient.' }
  }
  if (count > MAX_RECIPIENTS) {
    return { error: `A message can go to at most ${MAX_RECIPIENTS} recipients.` }
  }
  const thread = draft.inReplyTo ? { inReplyTo: draft.inReplyTo, references: draft.references ?? [] } : {}
  return { request: { from: { address: me }, to, cc, bcc, subject: draft.subject, text: draft.text, ...thread } }
}
