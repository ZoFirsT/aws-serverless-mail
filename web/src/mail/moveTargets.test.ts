import { describe, expect, it } from 'vitest'
import type { Folder } from '../api/types'
import { moveTargets } from './moveTargets'

const folder = (id: string, role?: string): Folder => ({ id, name: id, role, total: 0, unseen: 0, sizeBytes: 0 })
const FOLDERS = [folder('inbox', 'inbox'), folder('sent', 'sent'), folder('drafts', 'drafts'), folder('trash', 'trash'), folder('01ABC')]
const ME = ['hello@example.net', 'team@example.net']

const received = { from: [{ email: 'alice@example.org' }], flags: [] }
const sent = { from: [{ email: 'Team@example.net' }], flags: ['\\Seen'] }
const draft = { from: [{ email: 'hello@example.net' }], flags: ['\\Draft', '\\Seen'] }

const ids = (from: string, messages: Parameters<typeof moveTargets>[2]) => moveTargets(FOLDERS, from, messages, ME).map((f) => f.id)

describe('moveTargets', () => {
  it('leaves out the folder the message is in', () => {
    expect(ids('inbox', [received])).not.toContain('inbox')
  })

  it('offers neither Sent nor Drafts for mail someone else sent', () => {
    expect(ids('inbox', [received])).toEqual(['trash', '01ABC'])
  })

  it('offers Sent for mail from any of my addresses, so it can go back there', () => {
    expect(ids('trash', [sent])).toEqual(['inbox', 'sent', '01ABC'])
  })

  it('offers Drafts for a draft, and not Sent: it was never sent', () => {
    expect(ids('trash', [draft])).toEqual(['inbox', 'drafts', '01ABC'])
  })

  it('offers a folder for several messages only when it suits them all', () => {
    expect(ids('trash', [sent, received])).toEqual(['inbox', '01ABC'])
    expect(ids('trash', [sent, draft])).toEqual(['inbox', '01ABC'])
  })
})
