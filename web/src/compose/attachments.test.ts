import { describe, expect, it } from 'vitest'
import { attachmentsOf, checkNewFiles, MAX_ATTACHMENT_BYTES, MAX_ATTACHMENTS, mediaType, type AttachedFile } from './attachments'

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
