import { describe, expect, it } from 'vitest'
import type { Attachment } from '../api/types'
import { MAX_INLINE_IMAGES, splitAttachments } from './inlineImages'

function image(part: string, contentId: string): Attachment {
  return { part, contentId, contentType: 'image/png', inline: true, size: 10 }
}

const PDF: Attachment = { part: '9', filename: 'a.pdf', contentType: 'application/pdf', size: 10 }

describe('splitAttachments', () => {
  it('shows the images the message refers to, and lists every other part as a file', () => {
    const logo = image('2', 'logo@example.org')
    const photo = image('3', 'photo@example.org')

    const split = splitAttachments({ html: '<p><img src="cid:logo@example.org"></p>', attachments: [logo, photo, PDF] })

    expect(split).toEqual({ shown: [logo], files: [photo, PDF] })
  })

  it('finds a reference whatever its case or percent-encoding', () => {
    const logo = image('2', 'logo 1@example.org')

    expect(splitAttachments({ html: '<img src="CID:logo%201@example.org">', attachments: [logo] }).shown).toEqual([logo])
  })

  it('survives a reference that cannot be decoded', () => {
    expect(splitAttachments({ html: '<img src="cid:%E0%A4%A">', attachments: [PDF] })).toEqual({ shown: [], files: [PDF] })
  })

  it('lists the images of a plain-text message as files', () => {
    const photo = image('2', 'photo@example.org')

    expect(splitAttachments({ attachments: [photo] })).toEqual({ shown: [], files: [photo] })
    expect(splitAttachments({})).toEqual({ shown: [], files: [] })
  })

  it('shows only so many, and lists the rest', () => {
    const images = Array.from({ length: MAX_INLINE_IMAGES + 1 }, (_, i) => image(String(i + 2), `i${i}`))
    const html = images.map((a) => `<img src="cid:${a.contentId}">`).join('')

    const split = splitAttachments({ html, attachments: images })

    expect(split.shown).toHaveLength(MAX_INLINE_IMAGES)
    expect(split.files).toEqual(images.slice(MAX_INLINE_IMAGES))
  })
})
