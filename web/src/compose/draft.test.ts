import { describe, expect, it } from 'vitest'
import type { MessageDetail } from '../api/types'
import { th } from '../i18n/messages'
import { forwardDraft, isSavedDraft, newDraft, parseAddresses, replyDraft, savedDraft, toDraftRequest, toSendRequest, withSignature } from './draft'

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

  it('takes a domain in any script, which the API turns into ASCII, but not such a mailbox name', () => {
    expect(parseAddresses('somchai@ไทย.com, a@exämple.org, สมชาย@example.org')).toEqual({
      addresses: [{ address: 'somchai@ไทย.com' }, { address: 'a@exämple.org' }],
      invalid: ['สมชาย@example.org'],
    })
  })

  it('refuses what the API would: dot rules, #, lengths', () => {
    const long = `${'a'.repeat(65)}@example.org`
    const label = `a@${'b'.repeat(64)}.org`
    expect(parseAddresses(['a..b@x.org', '.a@x.org', 'a.@x.org', 'a#b@x.org', long, label].join(',')).addresses).toEqual([])
  })

  it('keeps a quoted name with a comma together', () => {
    expect(parseAddresses('"Smith, John" <john@example.org>, ann@example.org').addresses).toEqual([
      { name: 'Smith, John', address: 'john@example.org' },
      { address: 'ann@example.org' },
    ])
  })
})

describe('drafts', () => {
  it('starts a new message empty', () => {
    expect(newDraft()).toEqual({ kind: 'new', to: '', cc: '', bcc: '', subject: '', text: '' })
  })

  it('replies to the sender, quoting the message, in its thread', () => {
    const draft = replyDraft(detail(), [ME], false)

    expect(draft.to).toBe('Alice <alice@example.org>')
    expect(draft.cc).toBe('')
    expect(draft.subject).toBe('Re: Plans')
    expect(draft.inReplyTo).toBe('<m1@example.org>')
    expect(draft.references).toEqual(['<root@example.org>', '<m1@example.org>'])
    expect(draft.text).toMatch(/^\n\nOn .+, Alice wrote:\n> See you at noon\.\n> Bring snacks\.$/)
  })

  it('replies to the Reply-To address when the message has one', () => {
    expect(replyDraft(detail({ replyTo: [{ email: 'list@example.org' }] }), [ME], false).to).toBe('list@example.org')
  })

  it('replies to everyone but me, each once', () => {
    const draft = replyDraft(detail(), [ME], true)

    expect(draft.to).toBe('Alice <alice@example.org>')
    expect(draft.cc).toBe('bob@example.org, Carol <carol@example.org>')
  })

  it('does not stack reply prefixes, and keeps at most 50 references', () => {
    const many = Array.from({ length: 60 }, (_, i) => `r${i}@example.org`)
    const lower = { ...detail(), message: { ...detail().message, subject: 'RE: Plans' } }
    const long = replyDraft(detail({ references: many }), [ME], false)

    expect(replyDraft(lower, [ME], false).subject).toBe('Re: Plans')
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

  it('makes names and subjects from the message sendable', () => {
    const odd = {
      ...detail({ text: 'one\r\ntwo\r\n' }),
      message: {
        ...detail().message,
        subject: `Plans\t${'x'.repeat(300)}`,
        from: [{ name: 'Smith, John', email: 'john@example.org' }],
        to: [{ name: 'B'.repeat(80), email: 'bob@example.org' }],
      },
    }
    const draft = replyDraft(odd, [ME], true)

    expect(draft.to).toBe('"Smith, John" <john@example.org>')
    expect(parseAddresses(draft.to).addresses).toEqual([{ name: 'Smith, John', address: 'john@example.org' }])
    expect(parseAddresses(draft.cc).addresses[0]?.name).toHaveLength(64)
    expect([...draft.subject].length).toBeLessThanOrEqual(250)
    expect(draft.subject).not.toMatch(/\t/)
    expect(draft.text).toContain('> one\n> two')
    expect(draft.text).not.toContain('\r')
    expect('error' in toSendRequest(draft, { address: ME })).toBe(false)
  })

  it('replies unthreaded to a message whose ID the API would refuse, and drops bad references', () => {
    expect(replyDraft(detail({ messageId: 'no-at-sign' }), [ME], false).inReplyTo).toBeUndefined()
    expect(replyDraft(detail({ references: ['bad ref@x.org', 'ok@x.org'] }), [ME], false).references).toEqual([
      '<ok@x.org>',
      '<m1@example.org>',
    ])
  })

  it('treats every address I may send as as mine', () => {
    const mine = [ME, 'sales@example.net']
    const asAlias = { ...detail(), message: { ...detail().message, from: [{ email: 'Sales@Example.net' }], to: [{ email: 'bob@example.org' }] } }
    const toAlias = { ...detail(), message: { ...detail().message, to: [{ email: 'sales@example.net' }, { email: 'bob@example.org' }] } }

    expect(replyDraft(asAlias, mine, false).to).toBe('bob@example.org')
    expect(replyDraft(toAlias, mine, true).cc).toBe('bob@example.org, Carol <carol@example.org>')
    expect(replyDraft(toAlias, mine, true).receivedAs).toEqual(['sales@example.net', 'bob@example.org', 'carol@example.org', 'hello@example.net'])
  })

  it('replies to the recipients of my own message', () => {
    const mine = { ...detail(), message: { ...detail().message, from: [{ email: ME }], to: [{ email: 'bob@example.org' }] } }

    expect(replyDraft(mine, [ME], false).to).toBe('bob@example.org')
  })

  it('strips every stacked prefix', () => {
    const stacked = { ...detail(), message: { ...detail().message, subject: 'Re: RE: re: Plans' } }

    expect(replyDraft(stacked, [ME], false).subject).toBe('Re: Plans')
  })

  it('quotes nothing when the body is not available', () => {
    const missing = { ...detail(), body: null, bodyMissing: true }

    expect(replyDraft(missing, [ME], false).text).toBe('')
    expect(replyDraft(missing, [ME], false).inReplyTo).toBeUndefined()
  })
})

describe('toSendRequest', () => {
  it('sends from me, with the thread headers of a reply', () => {
    const draft = { ...replyDraft(detail(), [ME], true), bcc: 'secret@example.org' }

    expect(toSendRequest(draft, { address: ME })).toEqual({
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

  it('refuses names, subjects and bodies the API would refuse', () => {
    const base = { ...newDraft(), to: 'alice@example.org' }

    expect(toSendRequest({ ...base, to: `${'N'.repeat(65)} <a@example.org>` }, { address: ME })).toEqual({ error: expect.stringContaining('Name too long') })
    expect(toSendRequest({ ...base, to: 'Eve\u202E <a@example.org>' }, { address: ME })).toEqual({ error: expect.stringContaining('cannot be sent') })
    expect(toSendRequest({ ...base, subject: 'x'.repeat(251) }, { address: ME })).toEqual({ error: 'The subject is too long (at most 250 characters).' })
    expect(toSendRequest({ ...base, subject: 'a\tb' }, { address: ME })).toEqual({ error: 'The subject has a character that cannot be sent.' })
    const tooLong = { error: 'The message is too long (at most 1 MB with its formatting).' }
    expect(toSendRequest({ ...base, text: 'x'.repeat((1 << 20) + 1) }, { address: ME })).toEqual(tooLong)
    // The text and its HTML count together, as the API counts them.
    const half = 'x'.repeat(1 << 19)
    expect(toSendRequest({ ...base, text: half, html: `<p>${half}</p>` }, { address: ME })).toEqual(tooLong)
  })

  it('sends the HTML with its text, and no HTML part for an empty message', () => {
    const base = { ...newDraft(), to: 'alice@example.org' }

    expect(toSendRequest({ ...base, text: 'Hi', html: '<p>Hi</p>' }, { address: ME })).toEqual({
      request: expect.objectContaining({ text: 'Hi', html: '<p>Hi</p>' }),
    })
    for (const text of ['', ' \n ']) {
      expect(toSendRequest({ ...base, text, html: '<p></p>' }, { address: ME })).toEqual({ request: expect.not.objectContaining({ html: expect.anything() }) })
    }
  })

  it('names the problem instead of sending', () => {
    expect(toSendRequest(newDraft(), { address: ME })).toEqual({ error: 'Add at least one recipient.' })
    expect(toSendRequest({ ...newDraft(), to: 'alice@example.org, oops' }, { address: ME })).toEqual({ error: 'Not an address: oops' })
    const many = Array.from({ length: 51 }, (_, i) => `u${i}@example.org`).join(', ')
    expect(toSendRequest({ ...newDraft(), to: many }, { address: ME })).toEqual({ error: 'A message can go to at most 50 recipients.' })
  })
})

describe('withSignature', () => {
  it('puts the signature under a delimiter line, above any quote', () => {
    expect(withSignature(newDraft(), 'Alice\nACME').text).toBe('\n\n-- \nAlice\nACME')
    const reply = replyDraft(detail(), [ME], false)
    expect(withSignature(reply, 'Alice').text).toBe(`\n\n-- \nAlice${reply.text}`)
  })

  it('leaves the draft alone without a signature', () => {
    const draft = newDraft()

    expect(withSignature(draft, '')).toBe(draft)
    expect(withSignature(draft, ' \n ')).toBe(draft)
    expect(withSignature(draft, undefined)).toBe(draft)
  })
})

describe('toDraftRequest', () => {
  it('saves a draft that has no recipients yet', () => {
    expect(toDraftRequest({ ...newDraft(), subject: 'Ideas', text: 'later', html: '<p>later</p>' }, { address: ME })).toEqual({
      request: { from: { address: ME }, to: [], cc: [], bcc: [], subject: 'Ideas', text: 'later', html: '<p>later</p>' },
    })
  })

  it('waits for addresses that are not finished', () => {
    expect(toDraftRequest({ ...newDraft(), to: 'carol@exa' }, { address: ME })).toEqual({ error: 'Not an address: carol@exa' })
  })
})

describe('savedDraft', () => {
  const saved = (): MessageDetail => {
    const d = detail({
      text: 'Half done',
      html: '<p>Half <b>done</b></p>',
      bcc: [{ email: 'secret@example.org' }],
      inReplyTo: ['m0@example.org'],
      references: ['root@example.org', 'm0@example.org'],
    })
    return {
      ...d,
      message: { ...d.message, folder: 'drafts', uid: 9, flags: ['\\Draft', '\\Seen'], from: [{ email: 'sales@example.net' }] },
    }
  }

  it('forwards an inline image that the message does not show, like any other file (#114)', () => {
    const d = detail()
    const image = (part: string, contentId: string) => ({ part, contentId, filename: `${contentId}.png`, contentType: 'image/png', size: 9, inline: true })

    const draft = forwardDraft({
      ...d,
      body: { ...d.body!, html: '<img src="cid:logo">', attachments: [image('2', 'logo'), image('3', 'photo')] },
    })

    expect(draft.attachments?.map((a) => a.filename)).toEqual(['photo.png'])
  })

  it('opens a saved draft with its files, as parts of it (#86)', () => {
    const d = saved()
    const withFiles = {
      ...d,
      body: {
        ...d.body!,
        attachments: [
          { part: '2', filename: 'report.pdf', contentType: 'application/pdf', size: 15 },
          { part: '3', filename: 'logo.png', contentType: 'image/png', size: 9, inline: true },
        ],
      },
    }

    const draft = savedDraft(withFiles)

    expect(draft.forwardOf).toEqual({ folder: 'drafts', uid: 9 })
    expect(draft.attachments).toEqual([
      { key: 'part-2', filename: 'report.pdf', contentType: 'application/pdf', size: 15, source: { kind: 'forward', part: '2' } },
    ])
  })

  it('opens a saved draft as it was, to go on writing it', () => {
    expect(savedDraft(saved())).toEqual({
      kind: 'draft',
      savedUid: 9,
      from: 'sales@example.net',
      to: 'hello@example.net, bob@example.org',
      cc: 'Carol <carol@example.org>, Hello@Example.net',
      bcc: 'secret@example.org',
      subject: 'Plans',
      text: 'Half done',
      html: '<p>Half <b>done</b></p>',
      inReplyTo: '<m0@example.org>',
      references: ['<root@example.org>', '<m0@example.org>'],
    })
  })

  it('tells a draft from a message moved to Drafts', () => {
    expect(isSavedDraft(saved().message)).toBe(true)
    expect(isSavedDraft(detail().message)).toBe(false)
  })

  it('does not add the signature again', () => {
    const draft = savedDraft(saved())

    expect(withSignature(draft, 'Hello Team')).toBe(draft)
  })
})

describe('drafts in Thai', () => {
  it('quote and forward in the writer’s language and calendar', () => {
    const reply = replyDraft(detail(), [ME], false, th.compose, 'th-TH')
    const forward = forwardDraft(detail(), th.compose, 'th-TH')

    expect(reply.text).toMatch(/เมื่อ .*25\d\d.* เขียนว่า:\n> /)
    expect(forward.text).toContain('---------- ข้อความที่ส่งต่อ ----------')
    expect(forward.text).toContain('หัวเรื่อง: ')
    // Subject prefixes stay as every mail app reads them.
    expect(reply.subject.startsWith('Re: ')).toBe(true)
  })

  it('say what to fix in Thai', () => {
    expect(toSendRequest({ ...newDraft(), to: '' }, { address: ME }, th.compose)).toEqual({ error: 'ใส่ผู้รับอย่างน้อยหนึ่งคน' })
    expect(toSendRequest({ ...newDraft(), to: 'nope' }, { address: ME }, th.compose)).toEqual({ error: 'ไม่ใช่ที่อยู่อีเมล: nope' })
  })
})

