import type { Attribute, Editor } from '@tiptap/core'
import type { Node as ProseMirrorNode } from '@tiptap/pm/model'
import Link from '@tiptap/extension-link'
import StarterKit from '@tiptap/starter-kit'

/**
 * A link keeps only its address: a pasted link's target, rel, class or
 * title would go out as written, so every link gets the same safe ones.
 */
const SafeLink = Link.extend({
  addAttributes() {
    const inherited: Record<string, Attribute> = this.parent?.() ?? {}
    return { href: inherited.href ?? { default: null } }
  },
}).configure({
  // A link opens from the reading pane, not while writing.
  openOnClick: false,
  autolink: true,
  defaultProtocol: 'https',
})

/**
 * What a message may hold: paragraphs, bold, italic, underline, strike,
 * lists, quotes and links. Headings, code and rules stay out: mail clients
 * show them unevenly, and the plain-text part could not say them well.
 */
export const EXTENSIONS = [
  StarterKit.configure({
    heading: false,
    code: false,
    codeBlock: false,
    horizontalRule: false,
    // An empty line after a closing quote would be sent as trailing text.
    trailingNode: false,
    link: false,
  }),
  SafeLink,
]

const QUOTE = /^> ?/
const ESCAPES: Readonly<Record<string, string>> = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }

function escapeHtml(text: string): string {
  return text.replace(/[&<>"']/g, (c) => ESCAPES[c] ?? c)
}

function paragraphs(lines: readonly string[]): string {
  return lines.map((line) => `<p>${escapeHtml(line)}</p>`).join('')
}

/** Each run of quoted lines becomes a quote of those lines, one level off, nested as deep as they go. */
function linesToHtml(lines: readonly string[]): string {
  let html = ''
  let quoted: string[] = []
  const closeQuote = () => {
    if (quoted.length > 0) {
      html += `<blockquote>${linesToHtml(quoted)}</blockquote>`
      quoted = []
    }
  }
  for (const line of lines) {
    if (QUOTE.test(line)) {
      quoted.push(line.replace(QUOTE, ''))
      continue
    }
    closeQuote()
    html += paragraphs([line])
  }
  closeQuote()
  return html
}

/**
 * A draft's plain text as editor content: a paragraph per line, and quoted
 * ("> ") lines as quotes. HTML keeps no run of spaces, so a forwarded
 * message's indentation shows only in the plain-text part.
 */
export function textToHtml(text: string): string {
  return linesToHtml(text.split('\n'))
}

/** A paragraph's text; a line break inside it starts a new line. */
function inlineLines(node: ProseMirrorNode): string[] {
  let text = ''
  node.forEach((child) => {
    if (child.isText) {
      text += child.text ?? ''
    } else if (child.type.name === 'hardBreak') {
      text += '\n'
    }
  })
  return text.split('\n')
}

function childLines(node: ProseMirrorNode): string[] {
  const lines: string[] = []
  node.forEach((child) => lines.push(...blockLines(child)))
  return lines
}

/** A list item's lines, the first after its marker and the rest under it. */
function itemLines(item: ProseMirrorNode, marker: string): string[] {
  const indent = ' '.repeat(marker.length)
  return childLines(item).map((line, i) => (i === 0 ? marker : indent) + line)
}

function blockLines(node: ProseMirrorNode): string[] {
  switch (node.type.name) {
    case 'paragraph':
      return inlineLines(node)
    case 'blockquote':
      return childLines(node).map((line) => (line ? `> ${line}` : '>'))
    case 'bulletList': {
      const lines: string[] = []
      node.forEach((item) => lines.push(...itemLines(item, '- ')))
      return lines
    }
    case 'orderedList': {
      const start = typeof node.attrs.start === 'number' ? node.attrs.start : 1
      const lines: string[] = []
      node.forEach((item, _, index) => lines.push(...itemLines(item, `${start + index}. `)))
      return lines
    }
    default:
      return node.isTextblock ? inlineLines(node) : childLines(node)
  }
}

/**
 * The message as plain text, for the part every mail client can show:
 * quotes with "> ", lists with "- " or "1. ", one line per paragraph.
 */
export function plainTextOf(editor: Pick<Editor, 'state'>): string {
  return childLines(editor.state.doc).join('\n')
}
