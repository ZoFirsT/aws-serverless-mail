import { describe, expect, it } from 'vitest'
import { formatAddresses, formatListDate, formatSize, isUnread } from './format'

const NOW = new Date('2026-12-13T15:00:00+07:00')

describe('format', () => {
  it('names a sender by name, else by address', () => {
    expect(formatAddresses([{ name: 'Alice', email: 'a@example.net' }, { email: 'b@example.net' }])).toBe(
      'Alice, b@example.net',
    )
    expect(formatAddresses([])).toBe('(unknown sender)')
  })

  it('shows the time for today, the day for this year, and the full date before that', () => {
    expect(formatListDate('2026-12-13T09:30:00+07:00', NOW, 'en-GB')).toBe('09:30')
    expect(formatListDate('2026-03-02T09:30:00+07:00', NOW, 'en-GB')).toBe('2 Mar')
    expect(formatListDate('2025-03-02T09:30:00+07:00', NOW, 'en-GB')).toBe('02/03/2025')
    expect(formatListDate('not a date', NOW, 'en-GB')).toBe('')
  })

  it('writes sizes in binary units', () => {
    expect(formatSize(512)).toBe('512 B')
    expect(formatSize(2048)).toBe('2 KB')
    expect(formatSize(5 * 1024 * 1024)).toBe('5.0 MB')
  })

  it('treats a message without \\Seen as unread', () => {
    expect(isUnread([])).toBe(true)
    expect(isUnread(['\\Flagged'])).toBe(true)
    expect(isUnread(['\\Seen'])).toBe(false)
  })
})
