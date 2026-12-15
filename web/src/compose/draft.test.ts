import { describe, expect, it } from 'vitest'
import type { MessageDetail } from '../api/types'
import { forwardDraft, newDraft, parseAddresses, replyDraft, toSendRequest } from './draft'

const ME = 'hello@example.net'

function detail(overrides: Partial<NonNullable<MessageDetail['body']>> = {}): MessageDetail {
  return {
    message: {
      folder: 'inbox',
      uid: 7,
      threadId: 't1',
      internalDate: '2026-12-15T09:30:00Z',
      size: 100,
      subject: 'Plans',
      from: [{ name: 'Alice', email: 'alice@example.org' }],
      to: [{ email: ME }, { email: 'bob@example.org' }],
      snippet: '',
      hasAttachments: false,
      flags: [],
      modseq: 1,
    },
    body: {
      subject: 'Plans',
      text: 'See you at noon.\nBring snacks.',
      cc: [{ name: 'Carol', email: 'carol@example.org' }, { email: 'Hello@Example.net' }],
      messageId: 'm1@example.org',
      references: ['root@example.org'],
      date: '2026-12-15T09:30:00Z',
      ...overrides,
    },
    bodyTooLarge: false,
    bodyMissing: false,
  }
}

describe('parseAddresses', () => {
  it('reads addresses separated by commas, semicolons or lines, with optional names', () => {
    expect(parseAddresses('alice@example.org, Bob Smith <bob@example.org>;\n"Carol" <CAROL@example.org>')).toEqual({
      addresses: [
        { address: 'alice@example.org' },
        { name: 'Bob Smith', address: 'bob@example.org' },
        { name: 'Carol', address: 'carol@example.org' },
      ],
      invalid: [],
    })
  })

  it('lists what is not an address, and ignores empty parts', () => {
    expect(parseAddresses('alice@example.org, , nobody, x@[1.2.3.4]')).toEqual({
      addresses: [{ address: 'alice@example.org' }],
      invalid: ['nobody', 'x@[1.2.3.4]'],
    })
  })
})

describe('drafts', () => {
  it('starts a new message empty', () => {
    expect(newDraft()).toEqual({ to: '', cc: '', bcc: '', subject: '', text: '' })
  })

  it('replies to the sender, quoting the message, in its thread', () => {
    const draft = replyDraft(detail(), ME, false)

    expect(draft.to).toBe('Alice <alice@example.org>')
    expect(draft.cc).toBe('')
    expect(draft.subject).toBe('Re: Plans')
    expect(draft.inReplyTo).toBe('<m1@example.org>')
    expect(draft.references).toEqual(['<root@example.org>', '<m1@example.org>'])
    expect(draft.text).toMatch(/^\n\nOn .+, Alice wrote:\n> See you at noon\.\n> Bring snacks\.$/)
  })

  it('replies to the Reply-To address when the message has one', () => {
    expect(replyDraft(detail({ replyTo: [{ email: 'list@example.org' }] }), ME, false).to).toBe('list@example.org')
  })

  it('replies to everyone but me, each once', () => {
    const draft = replyDraft(detail(), ME, true)

    expect(draft.to).toBe('Alice <alice@example.org>')
    expect(draft.cc).toBe('bob@example.org, Carol <carol@example.org>')
  })

  it('does not stack reply prefixes, and keeps at most 50 references', () => {
    const many = Array.from({ length: 60 }, (_, i) => `r${i}@example.org`)
    const lower = { ...detail(), message: { ...detail().message, subject: 'RE: Plans' } }
    const long = replyDraft(detail({ references: many }), ME, false)

    expect(replyDraft(lower, ME, false).subject).toBe('Re: Plans')
    expect(long.references).toHaveLength(50)
    expect(long.references?.at(-1)).toBe('<m1@example.org>')
  })

  it('forwards with the original headers and text, and no thread', () => {
    const draft = forwardDraft(detail())

    expect(draft.to).toBe('')
    expect(draft.subject).toBe('Fwd: Plans')
    expect(draft.inReplyTo).toBeUndefined()
    expect(draft.text).toContain('---------- Forwarded message ----------')
    expect(draft.text).toContain('From: Alice <alice@example.org>')
    expect(draft.text).toContain('Subject: Plans')
    expect(draft.text).toContain('See you at noon.')
  })

  it('quotes nothing when the body is not available', () => {
    const missing = { ...detail(), body: null, bodyMissing: true }

    expect(replyDraft(missing, ME, false).text).toBe('')
    expect(replyDraft(missing, ME, false).inReplyTo).toBeUndefined()
  })
})

describe('toSendRequest', () => {
  it('sends from me, with the thread headers of a reply', () => {
    const draft = { ...replyDraft(detail(), ME, true), bcc: 'secret@example.org' }

    expect(toSendRequest(draft, ME)).toEqual({
      request: {
        from: { address: ME },
        to: [{ name: 'Alice', address: 'alice@example.org' }],
        cc: [{ address: 'bob@example.org' }, { name: 'Carol', address: 'carol@example.org' }],
        bcc: [{ address: 'secret@example.org' }],
        subject: 'Re: Plans',
        text: draft.text,
        inReplyTo: '<m1@example.org>',
        references: ['<root@example.org>', '<m1@example.org>'],
      },
    })
  })

  it('names the problem instead of sending', () => {
    expect(toSendRequest(newDraft(), ME)).toEqual({ error: 'Add at least one recipient.' })
    expect(toSendRequest({ ...newDraft(), to: 'alice@example.org, oops' }, ME)).toEqual({ error: 'Not an address: oops' })
    const many = Array.from({ length: 51 }, (_, i) => `u${i}@example.org`).join(', ')
    expect(toSendRequest({ ...newDraft(), to: many }, ME)).toEqual({ error: 'A message can go to at most 50 recipients.' })
  })
})
