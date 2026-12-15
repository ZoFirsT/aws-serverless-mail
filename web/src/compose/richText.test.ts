import { Editor } from '@tiptap/core'
import { afterEach, describe, expect, it } from 'vitest'
import { EXTENSIONS, plainTextOf, textToHtml } from './richText'

const editors: Editor[] = []

function editorWith(html: string): Editor {
  const editor = new Editor({ extensions: EXTENSIONS, content: html })
  editors.push(editor)
  return editor
}

afterEach(() => {
  editors.splice(0).forEach((e) => e.destroy())
})

describe('textToHtml', () => {
  it('makes paragraphs of lines, and keeps blank lines', () => {
    expect(textToHtml('Hi\nthere\n\nBye')).toBe('<p>Hi</p><p>there</p><p></p><p>Bye</p>')
  })

  it('escapes what would be markup', () => {
    expect(textToHtml('<b>"x" & \'y\'</b>')).toBe('<p>&lt;b&gt;&quot;x&quot; &amp; &#39;y&#39;&lt;/b&gt;</p>')
  })

  it('turns a run of quoted lines into one quote, and a quote in it into a nested one', () => {
    expect(textToHtml('\n\nOn Monday, Alice wrote:\n> See you\n> > earlier\nAfter')).toBe(
      '<p></p><p></p><p>On Monday, Alice wrote:</p><blockquote><p>See you</p><blockquote><p>earlier</p></blockquote></blockquote><p>After</p>',
    )
  })

  it('gives an empty draft one empty paragraph', () => {
    expect(textToHtml('')).toBe('<p></p>')
  })
})

describe('plainTextOf', () => {
  it('writes paragraphs on their own lines', () => {
    expect(plainTextOf(editorWith('<p>Hi</p><p>there</p>'))).toBe('Hi\nthere')
  })

  it('quotes a quote line by line', () => {
    expect(plainTextOf(editorWith('<p>Sure</p><blockquote><p>Lunch?</p><p>At noon</p></blockquote>'))).toBe('Sure\n> Lunch?\n> At noon')
  })

  it('writes bulleted and numbered lists as text', () => {
    const editor = editorWith('<ul><li><p>milk</p></li><li><p>eggs</p></li></ul><ol><li><p>first</p></li><li><p>second</p></li></ol>')

    expect(plainTextOf(editor)).toBe('- milk\n- eggs\n1. first\n2. second')
  })

  it('keeps the text of bold and italic words', () => {
    expect(plainTextOf(editorWith('<p>a <strong>bold</strong> and <em>quiet</em> word</p>'))).toBe('a bold and quiet word')
  })

  it('reads back a reply as it was written', () => {
    const text = 'Thanks\n\nOn Monday, Alice wrote:\n> See you\n> > earlier\n> at noon'

    expect(plainTextOf(editorWith(textToHtml(text)))).toBe(text)
  })
})

describe('EXTENSIONS', () => {
  it('keeps the address of a pasted link, and nothing else of it', () => {
    const html = editorWith('<p><a href="https://example.org/a" target="_self" rel="" class="x" title="t">site</a></p>').getHTML()

    expect(html).toBe('<p><a target="_blank" rel="noopener noreferrer nofollow" href="https://example.org/a">site</a></p>')
  })

  it('sends no script link', () => {
    const html = editorWith('<p><a href="javascript:alert(1)">a</a> <a href=" data:text/html,x">b</a></p>').getHTML()

    expect(html).not.toMatch(/javascript:|data:/)
  })

  it('drops pasted pictures, styles, scripts and headings to what a message may hold', () => {
    const html = editorWith('<h1>Title</h1><p style="color:red">Hi<img src="https://example.org/x.png"><script>x()</script></p>').getHTML()

    expect(html).toBe('<p>Title</p><p>Hi</p>')
  })
})
