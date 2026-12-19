import type { Attachment, MessageBody } from '../api/types'

/** Each one is a request that reads the whole message, so a message cannot ask for many. */
export const MAX_INLINE_IMAGES = 20

/**
 * The types the API serves as images (keptTypes in backend/internal/api/parts.go);
 * every other one, such as SVG, is a plain file.
 */
const SHOWN_TYPES = /^image\/(?:png|jpe?g|gif|webp)$/

const CID_URL = /^\s*cid:/i

/** The Content-ID a cid: URL names (RFC 2392), or undefined for any other URL. */
export function contentIdOf(url: string): string | undefined {
  if (!CID_URL.test(url)) {
    return undefined
  }
  const id = url.replace(CID_URL, '').trim()
  try {
    return decodeURIComponent(id)
  } catch {
    // Not percent-encoded: some senders write the Content-ID as it is.
    return id
  }
}

function referredIds(html: string): ReadonlySet<string> {
  // A parsed document loads nothing.
  const images = new DOMParser().parseFromString(html, 'text/html').querySelectorAll('img[src]')
  return new Set([...images].flatMap((image) => contentIdOf(image.getAttribute('src') ?? '') ?? []))
}

export interface SplitAttachments {
  /** Images that the message shows in its text. */
  readonly shown: readonly Attachment[]
  /** Everything else, for the reader to download. */
  readonly files: readonly Attachment[]
}

/**
 * Separates the images a message shows in its text from its files. A mail
 * program may mark a photo as inline without referring to it, and then only the
 * list of files can show that it is there.
 */
export function splitAttachments({ html, attachments = [] }: Pick<MessageBody, 'html' | 'attachments'>): SplitAttachments {
  const referred = html ? referredIds(html) : new Set<string>()
  const shown = attachments
    .filter((a) => a.inline && a.contentId && SHOWN_TYPES.test(a.contentType) && referred.has(a.contentId))
    // A cid: URL names one image; another with the same ID can only be a file.
    .filter((a, i, images) => images.findIndex((other) => other.contentId === a.contentId) === i)
    .slice(0, MAX_INLINE_IMAGES)
  return { shown, files: attachments.filter((a) => !shown.includes(a)) }
}
