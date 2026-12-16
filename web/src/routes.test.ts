import { describe, expect, it } from 'vitest'
import { formatRoute, parseRoute } from './routes'

describe('routes', () => {
  it.each([
    ['/', { folder: 'inbox' }],
    ['/mail/junk', { folder: 'junk' }],
    ['/mail/inbox/42', { folder: 'inbox', uid: 42 }],
    ['/mail/inbox/0', { folder: 'inbox' }],
    ['/mail/inbox/abc', { folder: 'inbox' }],
    ['/mail/a%20b/3', { folder: 'a b', uid: 3 }],
    ['/elsewhere', { folder: 'inbox' }],
    ['/mail/%E0%A4%A/3', { folder: 'inbox' }],
    ['/mail/../3', { folder: 'inbox' }],
    ['/mail/./3', { folder: 'inbox' }],
    ['/mail/inbox/1e3', { folder: 'inbox' }],
    ['/mail/inbox/0x10', { folder: 'inbox' }],
  ])('reads %s', (path, route) => {
    expect(parseRoute(path)).toEqual(route)
  })

  it.each([
    [{ folder: 'inbox' }, '/mail/inbox'],
    [{ folder: 'inbox', uid: 42 }, '/mail/inbox/42'],
    [{ folder: 'a b' }, '/mail/a%20b'],
  ])('writes %o', (route, path) => {
    expect(formatRoute(route)).toBe(path)
  })

  it.each([
    ['/mail/inbox', '?q=report', { folder: 'inbox', query: 'report' }],
    ['/mail/inbox/7', '?q=%E0%B8%A3%E0%B8%B2%E0%B8%A2%E0%B8%87%E0%B8%B2%E0%B8%99', { folder: 'inbox', uid: 7, query: 'รายงาน' }],
    ['/mail/inbox', '?q=%20%20', { folder: 'inbox' }],
    ['/mail/inbox', '?other=1', { folder: 'inbox' }],
  ])('reads the search of %s%s', (path, search, route) => {
    expect(parseRoute(path, search)).toEqual(route)
  })

  it.each([
    [{ folder: 'inbox', query: 'q3 report' }, '/mail/inbox?q=q3+report'],
    [{ folder: 'inbox', uid: 7, query: 'รายงาน' }, '/mail/inbox/7?q=%E0%B8%A3%E0%B8%B2%E0%B8%A2%E0%B8%87%E0%B8%B2%E0%B8%99'],
  ])('writes the search of %o', (route, path) => {
    expect(formatRoute(route)).toBe(path)
  })
})
