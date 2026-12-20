import type { Address } from '../mail/format'

/** Shapes of the read API (backend/internal/api); see docs/architecture.md section 9. */
export interface Me {
  readonly userId: string
  readonly email: string
  readonly domain: string
  readonly role: string
}

export interface Folder {
  readonly id: string
  readonly name: string
  readonly role?: string
  readonly total: number
  readonly unseen: number
  readonly sizeBytes: number
}

export interface MessageSummary {
  readonly folder: string
  readonly uid: number
  readonly threadId: string
  readonly internalDate: string
  readonly size: number
  readonly subject: string
  readonly from: readonly Address[]
  readonly to: readonly Address[]
  readonly snippet: string
  readonly hasAttachments: boolean
  readonly flags: readonly string[]
  readonly modseq: number
  /** On a Sent copy: each recipient's delivery state, by address (#20). */
  readonly delivery?: Readonly<Record<string, RecipientState>>
}

/** How far one recipient's copy got, as SES reported it. */
export interface RecipientState {
  /** Open by design: a state added later still type-checks, and the app shows its name. */
  readonly status: 'delayed' | 'delivered' | 'bounced' | 'rejected' | 'complained' | (string & {})
  readonly at: string
  /** The receiving server's reply: text from outside, never markup. */
  readonly detail?: string
}

export interface Attachment {
  readonly part: string
  readonly filename?: string
  readonly contentType: string
  /** Without angle brackets; the HTML refers to it as cid:. */
  readonly contentId?: string
  readonly inline?: boolean
  readonly size: number
}

/** The parsed message (parsed/{id}.json). */
export interface MessageBody {
  readonly subject: string
  readonly text: string
  readonly html?: string
  /** All of them; the summary keeps the first few. */
  readonly to?: readonly Address[]
  readonly cc?: readonly Address[]
  /** Only in a draft of mine (#18): received mail does not show its Bcc. */
  readonly bcc?: readonly Address[]
  readonly attachments?: readonly Attachment[]
  /** Without angle brackets, as the parser keeps them; replies thread on these. */
  readonly messageId?: string
  readonly inReplyTo?: readonly string[]
  readonly references?: readonly string[]
  readonly replyTo?: readonly Address[]
  readonly date?: string
}

export interface MessageDetail {
  readonly message: MessageSummary
  readonly body: MessageBody | null
  readonly bodyTooLarge: boolean
  readonly bodyMissing: boolean
}

/** An address the user may send as (GET /api/identities). */
export interface Identity {
  readonly address: string
  readonly kind: 'mailbox' | 'alias'
  /** My sender name, the same on every address; missing or empty while I have none. */
  readonly name?: string
}

/** The text added under each message I write (GET/PUT /api/settings/signature). */
/** My automatic reply while away (#23). Dates are ISO times; missing means no bound. */
export interface Vacation {
  readonly enabled: boolean
  readonly subject: string
  readonly text: string
  readonly start?: string
  readonly end?: string
  readonly updatedAt?: string
}

/** Where my new mail is copied, outside the platform (#23). */
/** An address outside the platform, used once the code sent to it is entered. */
export interface ConfirmedAddress {
  readonly address?: string
  readonly verified: boolean
  /** A code was sent and waits to be entered. */
  readonly pending: boolean
}

export interface Forwarding extends ConfirmedAddress {
  /** Why the platform turned forwarding to the address off: it takes no mail, or reported a copy as spam. */
  readonly stopped?: 'refused' | 'complained'
}

/** Which new mail my devices show, and how (#28). */
export interface NotificationRules {
  readonly hideSubject: boolean
  /** Addresses, or domains as "@example.com"; empty for everyone. */
  readonly onlyFrom: readonly string[]
  /** Times as "22:00"; null for none. */
  readonly quiet: { readonly from: string; readonly to: string; readonly zone: string } | null
}

/** A browser that shows my new mail. */
export interface NotificationDevice {
  readonly id: string
  readonly name: string
  readonly addedAt: string
}

export interface Notifications extends NotificationRules {
  /** The platform's key, which browsers subscribe with. */
  readonly publicKey: string
  readonly devices: readonly NotificationDevice[]
}

export interface Signature {
  readonly text: string
  /** Missing until the signature is first saved. */
  readonly updatedAt?: string
}
