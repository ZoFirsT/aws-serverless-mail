import type { Editor } from '@tiptap/core'
import type { Node as ProseMirrorNode } from '@tiptap/pm/model'
import StarterKit from '@tiptap/starter-kit'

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
    // A link opens from the reading pane, not while writing.
    link: { openOnClick: false, autolink: true, defaultProtocol: 'https' },
  }),
]

const QUOTE = /^> ?/
const ESCAPES: Readonly<Record<string, string>> = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }

function escapeHtml(text: string): string {
  return text.replace(/[&<>"']/g, (c) => ESCAPES[c] ?? c)
}

function paragraphs(lines: readonly string[]): string {
  return lines.map((line) => `<p>${escapeHtml(line)}</p>`).join('')
}

/**
 * A draft's plain text as editor content: a paragraph per line, and each run
 * of quoted ("> ") lines as one quote, one level taken off.
 */
export function textToHtml(text: string): string {
  let html = ''
  let quoted: string[] = []
  for (const line of text.split('\n')) {
    if (QUOTE.test(line)) {
      quoted.push(line.replace(QUOTE, ''))
      continue
    }
    if (quoted.length > 0) {
      html += `<blockquote>${paragraphs(quoted)}</blockquote>`
      quoted = []
    }
    html += paragraphs([line])
  }
  if (quoted.length > 0) {
    html += `<blockquote>${paragraphs(quoted)}</blockquote>`
  }
  return html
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
