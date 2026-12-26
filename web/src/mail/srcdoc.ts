import DOMPurify from 'dompurify'
import { contentIdOf } from './inlineImages'

/** The parts of a parsed message that the reading pane renders. */
export interface MessageContent {
  readonly html?: string
  readonly text?: string
}

/** A link to each image inside the message, by Content-ID. */
export type InlineImages = ReadonlyMap<string, string>

const NO_IMAGES: InlineImages = new Map()

/**
 * The message's own policy. The iframe also inherits the page's policy and can
 * only narrow it, so this is what actually blocks tracking images by default.
 * The message's own images come from our mail bucket, which tells the sender nothing.
 */
function policy(allowRemoteImages: boolean, inlineImages: InlineImages): string {
  const origins = new Set([...inlineImages.values()].map((link) => new URL(link).origin))
  const images = ['img-src data: cid:', ...(allowRemoteImages ? ['https:'] : origins)].join(' ')
  // form-action, base-uri and frame-src do not fall back to default-src.
  return `default-src 'none'; ${images}; style-src 'unsafe-inline'; font-src data:; form-action 'none'; base-uri 'none'; frame-src 'none'`
}

/**
 * The server sanitizes at ingest; this is the second pass from the design.
 * Beyond DOMPurify's defaults it drops anything that could replace the policy,
 * move the base URL, navigate the frame or post a form.
 */
const SANITIZE_OPTIONS = {
  FORBID_TAGS: ['meta', 'base', 'link', 'form', 'input', 'button', 'textarea', 'select', 'area'],
  FORBID_ATTR: ['action', 'formaction'],
  // Keeps a <style> that opens the message; without it the parser moves it to <head> and it is lost.
  FORCE_BODY: true,
}

const BASE_STYLE =
  // Mail is shown as its sender made it, on white, in dark mode too (as Outlook and Gmail do).
  ':root{color-scheme:light}body{margin:0;padding:16px;color:#000;background:#fff;font-family:system-ui,"Segoe UI","Noto Sans Thai",sans-serif;font-size:14px;' +
  'line-height:1.5;word-wrap:break-word}pre{white-space:pre-wrap;font:inherit;margin:0}img{max-width:100%;height:auto}img[height="1"]{height:1px}a{overflow-wrap:anywhere}' +
  // Mail is often laid out 600px wide or more, which a phone cannot show: hold it to the screen.
  // max-width is not forced, so that a smaller cap of the sender's own still wins.
  '@media (max-width:600px){body{padding:12px}*{box-sizing:border-box;min-width:0!important}*{max-width:100%}' +
  // Safari lets a table ignore max-width: one set wider in pixels takes the width of
  // its content instead, so that a small table stays small.
  'table[data-fixed-width]{width:auto!important}[data-wide-cap]{max-width:100%!important}' +
  'td,th{width:auto!important;white-space:normal!important;overflow-wrap:anywhere}' +
  // A one-pixel spacer keeps its height; other pictures shrink in proportion.
  'img:not([height="1"]){height:auto!important}}'

function sanitize(html: string, inlineImages: InlineImages): string {
  const fragment = DOMPurify.sanitize(html, { ...SANITIZE_OPTIONS, RETURN_DOM_FRAGMENT: true })
  if (!fragment) {
    return ''
  }
  for (const link of fragment.querySelectorAll('a')) {
    link.setAttribute('target', '_blank')
    link.setAttribute('rel', 'noopener noreferrer')
  }
  for (const image of fragment.querySelectorAll('img')) {
    const link = inlineImages.get(contentIdOf(image.getAttribute('src') ?? '') ?? '')
    if (link) {
      image.setAttribute('src', link)
    }
  }
  for (const table of fragment.querySelectorAll('table')) {
    markFixedWidth(table)
  }
  for (const element of fragment.querySelectorAll<HTMLElement>('[style]')) {
    markWideCap(element)
  }
  // In the fragment's own document, which loads nothing: in the page's, a
  // browser may fetch the images before the message's policy applies.
  const holder = fragment.ownerDocument.createElement('div')
  holder.append(fragment)
  return holder.innerHTML
}

/** Marks a table set to a width other than a share of its box, for the narrow screen's rule. */
function markFixedWidth(table: HTMLTableElement): void {
  const width = (table.style.width || table.getAttribute('width') || '').trim()
  if (width && !width.endsWith('%')) {
    table.setAttribute('data-fixed-width', '')
  }
}

/** What a 320 px screen leaves a message between its margins. */
const NARROWEST_CONTENT_PX = 320 - 2 * 12

/** Marks an element whose own max-width could let it pass the edge of a narrow screen. */
function markWideCap(element: HTMLElement): void {
  const cap = element.style.maxWidth
  if (cap === 'none' || (cap.endsWith('px') && parseFloat(cap) > NARROWEST_CONTENT_PX)) {
    element.setAttribute('data-wide-cap', '')
  }
}

function bodyHtml(content: MessageContent, inlineImages: InlineImages): string {
  if (content.html) {
    return sanitize(content.html, inlineImages)
  }
  const pre = document.createElement('pre')
  pre.textContent = content.text ?? ''
  return pre.outerHTML
}

/**
 * Whether showing the message would fetch anything from the internet: images,
 * srcset, CSS url() or legacy background attributes, including protocol-relative
 * links. The policy blocks them either way; this decides whether to offer
 * "Show images".
 */
const REMOTE_REFERENCE = /(?:\b(?:src|srcset|background)\s*=\s*["']?|url\(\s*["']?)\s*(?:https?:)?\/\//i

export function hasRemoteContent(html: string): boolean {
  return REMOTE_REFERENCE.test(html)
}

/** Builds the srcdoc for the sandboxed reading pane, with the policy before any of the message. */
export function buildSrcdoc(content: MessageContent, allowRemoteImages: boolean, inlineImages: InlineImages = NO_IMAGES): string {
  return (
    '<!doctype html><html><head>' +
    `<meta http-equiv="Content-Security-Policy" content="${policy(allowRemoteImages, inlineImages)}">` +
    '<meta charset="utf-8">' +
    `<style>${BASE_STYLE}</style>` +
    `</head><body>${bodyHtml(content, inlineImages)}</body></html>`
  )
}
