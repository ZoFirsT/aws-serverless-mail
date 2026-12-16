import DOMPurify from 'dompurify'

/** The parts of a parsed message that the reading pane renders. */
export interface MessageContent {
  readonly html?: string
  readonly text?: string
}

/**
 * The message's own policy. The iframe also inherits the page's policy and can
 * only narrow it, so this is what actually blocks tracking images by default.
 */
function policy(allowRemoteImages: boolean): string {
  const images = allowRemoteImages ? 'img-src data: cid: https:' : 'img-src data: cid:'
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
  'line-height:1.5;word-wrap:break-word}pre{white-space:pre-wrap;font:inherit;margin:0}img{max-width:100%;height:auto}'

function sanitize(html: string): string {
  const fragment = DOMPurify.sanitize(html, { ...SANITIZE_OPTIONS, RETURN_DOM_FRAGMENT: true })
  if (!fragment) {
    return ''
  }
  for (const link of fragment.querySelectorAll('a')) {
    link.setAttribute('target', '_blank')
    link.setAttribute('rel', 'noopener noreferrer')
  }
  const holder = document.createElement('div')
  holder.append(fragment)
  return holder.innerHTML
}

function bodyHtml(content: MessageContent): string {
  if (content.html) {
    return sanitize(content.html)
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
export function buildSrcdoc(content: MessageContent, allowRemoteImages: boolean): string {
  return (
    '<!doctype html><html><head>' +
    `<meta http-equiv="Content-Security-Policy" content="${policy(allowRemoteImages)}">` +
    '<meta charset="utf-8">' +
    `<style>${BASE_STYLE}</style>` +
    `</head><body>${bodyHtml(content)}</body></html>`
  )
}
