import { describe, expect, it } from 'vitest'
import { attachmentsOf, checkNewFiles, MAX_ATTACHMENT_BYTES, MAX_ATTACHMENTS, mediaType, type AttachedFile, rebaseFiles, savedRequestOf } from './attachments'

function file(name: string, size = 10, type = 'text/plain'): File {
  const f = new File(['x'], name, { type })
  Object.defineProperty(f, 'size', { value: size })
  return f
}

const ready = (n: number, size = 10): AttachedFile[] =>
  Array.from({ length: n }, (_, i) => ({
    key: `k${i}`,
    filename: `f${i}.txt`,
    contentType: 'text/plain',
    size,
    source: { kind: 'upload', state: 'ready', uploadId: `U${i}`, progress: 1 },
  }))

describe('checkNewFiles', () => {
  it('takes ordinary files', () => {
    expect(checkNewFiles([], [file('a.pdf'), file('รายงาน.xlsx')])).toEqual({ error: undefined })
  })

  it('refuses files SES will not send, by extension', () => {
    expect(checkNewFiles([], [file('setup.EXE')]).error).toBe('Files of type .exe cannot be sent: setup.EXE')
  })

  it('refuses more files than a message can carry', () => {
    expect(checkNewFiles(ready(MAX_ATTACHMENTS), [file('one-more.txt')]).error).toBe(`A message can carry at most ${MAX_ATTACHMENTS} files.`)
  })

  it('refuses files over the size of a message, counting those attached', () => {
    const half = MAX_ATTACHMENT_BYTES / 2 + 1
    expect(checkNewFiles(ready(1, half), [file('b.bin', half)]).error).toBe('Files can be at most 25 MB together.')
    expect(checkNewFiles([], [file('empty.txt', 0)]).error).toBe('empty.txt is empty.')
  })
})

describe('attachmentsOf', () => {
  it('names uploads by ID and forwarded files by part', () => {
    const files: AttachedFile[] = [
      ...ready(1),
      { key: 'p2', filename: 'report.pdf', contentType: 'application/pdf', size: 99, source: { kind: 'forward', part: '2' } },
    ]

    expect(attachmentsOf(files, { folder: 'inbox', uid: 7 })).toEqual({
      attachments: [{ uploadId: 'U0', filename: 'f0.txt', contentType: 'text/plain' }],
      forward: { folder: 'inbox', uid: 7, parts: ['2'] },
    })
  })

  it('sends nothing for no files', () => {
    expect(attachmentsOf([], undefined)).toEqual({})
  })
})

describe('mediaType', () => {
  it("keeps the browser's type, unless it holds parts or is none", () => {
    expect(mediaType(file('a.pdf', 1, 'application/PDF'))).toBe('application/pdf')
    expect(mediaType(file('a.eml', 1, 'message/rfc822'))).toBe('application/octet-stream')
    expect(mediaType(file('a.bin', 1, ''))).toBe('application/octet-stream')
  })
})

describe('rebaseFiles', () => {
  const upload = (key: string, name: string, uploadId?: string): AttachedFile => ({
    key, filename: name, contentType: 'application/pdf', size: 4,
    source: { kind: 'upload', state: uploadId ? 'ready' : 'uploading', progress: uploadId ? 1 : 0.5, uploadId },
  })
  const part = (key: string, name: string, p: string): AttachedFile => ({
    key, filename: name, contentType: 'image/jpeg', size: 4, source: { kind: 'forward', part: p },
  })
  const saved = (p: string, from: string) => ({ part: p, filename: 'x', contentType: 'image/jpeg', size: 4, from })

  it('turns each posted file into the part it became, by the ref it came from', () => {
    const files = [part('p', 'a.jpg', '2'), upload('u1', 'a.jpg', 'up1'), upload('u2', 'later.pdf')]
    const posted = { attachments: [{ uploadId: 'up1', filename: 'a.jpg', contentType: 'image/jpeg' }], forward: { folder: 'inbox', uid: 4, parts: ['2'] } }

    const rebased = rebaseFiles(files, { folder: 'inbox', uid: 4 }, posted, 12, [saved('3', 'upload:up1'), saved('2', 'part:inbox/4/2')])

    expect(rebased?.forwardOf).toEqual({ folder: 'drafts', uid: 12 })
    expect(rebased?.files.map((f) => [f.key, f.source])).toEqual([
      ['p', { kind: 'forward', part: '2' }],
      ['u1', { kind: 'forward', part: '3' }],
      ['u2', files[2]?.source],
    ])
  })

  it('leaves an upload that finished after the save as an upload, and forgets one removed meanwhile', () => {
    const files = [upload('u1', 'a.pdf', 'up1'), upload('u3', 'c.pdf', 'up3')]
    const posted = { attachments: [{ uploadId: 'up1', filename: 'a.pdf', contentType: 'application/pdf' }, { uploadId: 'up2', filename: 'b.pdf', contentType: 'application/pdf' }] }

    const rebased = rebaseFiles(files, undefined, posted, 12, [saved('2', 'upload:up1'), saved('3', 'upload:up2')])

    expect(rebased?.files.map((f) => f.source.kind)).toEqual(['forward', 'upload'])
  })

  it('gives up when the answer cannot be matched exactly', () => {
    const files = [part('p', 'a.jpg', '2')]
    const posted = { forward: { folder: 'drafts', uid: 9, parts: ['2'] } }

    expect(rebaseFiles(files, { folder: 'drafts', uid: 9 }, posted, 12, [{ part: '2', contentType: 'image/jpeg', size: 4 }])).toBeUndefined()
    expect(rebaseFiles(files, { folder: 'drafts', uid: 9 }, posted, 12, [saved('2', 'part:drafts/9/7')])).toBeUndefined()
    expect(rebaseFiles(files, { folder: 'drafts', uid: 9 }, posted, 12, [])).toBeUndefined()
  })

  it('leaves a list with nothing saved and nothing forwarded as it is', () => {
    const files = [upload('u2', 'later.pdf')]

    expect(rebaseFiles(files, undefined, {}, 12, [])).toEqual({ files, forwardOf: undefined })
  })
})

describe('savedRequestOf', () => {
  it('stands for the posted request with all its files as parts of the new draft', () => {
    const posted = { subject: 'x', attachments: [{ uploadId: 'up1', filename: 'a', contentType: 'b' }], forward: { folder: 'inbox', uid: 4, parts: ['2'] } }

    expect(savedRequestOf(posted, 12, [{ part: '2', contentType: 'b', size: 1 }, { part: '3', contentType: 'b', size: 1 }])).toEqual({
      subject: 'x',
      forward: { folder: 'drafts', uid: 12, parts: ['2', '3'] },
    })
  })
})
