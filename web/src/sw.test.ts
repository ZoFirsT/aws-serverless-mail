import { describe, expect, it, vi } from 'vitest'
import source from '../public/sw.js?raw'

interface Shown {
  readonly title: string
  readonly options: { body?: string; tag: string; renotify: boolean; data: { uids: number[]; path: string } }
}

/** Runs the service worker in a stand-in for its global scope. */
function start({ language = 'en-US', windows = [] as { focused: boolean; postMessage: unknown; focus: unknown }[] } = {}) {
  const handlers: Record<string, (event: unknown) => void> = {}
  let shown: Shown[] = []
  let failing = false
  const openWindow = vi.fn()
  const self = {
    addEventListener: (type: string, handler: (event: unknown) => void) => (handlers[type] = handler),
    skipWaiting: vi.fn(),
    registration: {
      getNotifications: async () =>
        shown.map((one) => ({ data: one.options.data, close: () => (shown = shown.filter((other) => other !== one)) })),
      showNotification: async (title: string, options: Shown['options']) => {
        if (failing) {
          failing = false
          throw new Error('cannot show')
        }
        shown.push({ title, options })
      },
    },
    clients: { matchAll: async () => windows, openWindow },
  }
  new Function('self', 'navigator', source)(self, { language })
  const run = async (type: string, event: object) => {
    let work: Promise<unknown> | undefined
    handlers[type]!({ ...event, waitUntil: (promise: Promise<unknown>) => (work = promise) })
    await work
  }
  return {
    push: (text?: string) => run('push', { data: text === undefined ? null : { json: () => JSON.parse(text) } }),
    click: (data: unknown) => run('notificationclick', { notification: { close: vi.fn(), data } }),
    shown: () => shown,
    failOnce: () => (failing = true),
    openWindow,
  }
}

describe('the service worker', () => {
  it('shows who wrote and what about, and leads to the message', async () => {
    const worker = start()
    await worker.push('{"uid":7,"from":"Bob","subject":"Lunch?"}')
    expect(worker.shown()).toEqual([
      { title: 'Bob', options: expect.objectContaining({ body: 'Lunch?', renotify: true, data: { uids: [7], path: '/mail/inbox/7' } }) },
    ])
  })

  it('counts in one notification, and closes the old one itself', async () => {
    const worker = start()
    await worker.push('{"uid":7,"from":"Bob","subject":"Lunch?"}')
    await worker.push('{"uid":8,"from":"Eve"}')
    expect(worker.shown()).toHaveLength(1)
    expect(worker.shown()[0]).toMatchObject({ title: '2 new messages', options: { body: 'Eve: (no subject)', data: { uids: [7, 8], path: '/mail/inbox' } } })
  })

  it('counts messages that come at the same moment', async () => {
    const worker = start()
    await Promise.all([worker.push('{"uid":7,"from":"Bob"}'), worker.push('{"uid":8,"from":"Eve"}'), worker.push('{"uid":9,"from":"Ann"}')])
    expect(worker.shown()).toHaveLength(1)
    expect(worker.shown()[0]).toMatchObject({ title: '3 new messages', options: { data: { uids: [7, 8, 9] } } })
  })

  it('goes on after a notification that could not be shown', async () => {
    const worker = start()
    worker.failOnce()
    await expect(worker.push('{"uid":7,"from":"Bob"}')).rejects.toThrow('cannot show')
    await worker.push('{"uid":8,"from":"Eve"}')
    expect(worker.shown()).toHaveLength(1)
  })

  it('counts a message that comes twice once', async () => {
    const worker = start()
    await worker.push('{"uid":7,"from":"Bob","subject":"Lunch?"}')
    await worker.push('{"uid":7,"from":"Bob","subject":"Lunch?"}')
    expect(worker.shown()).toHaveLength(1)
    expect(worker.shown()[0]).toMatchObject({ title: 'Bob', options: { data: { uids: [7] } } })
  })

  it('tells nothing of a message whose sender and subject are hidden', async () => {
    const worker = start({ language: 'th' })
    await worker.push('{"uid":7}')
    expect(worker.shown()[0]).toMatchObject({ title: 'มีเมลใหม่', options: { body: undefined } })
    await worker.push('{"uid":8}')
    expect(worker.shown()[0]).toMatchObject({ title: 'มีเมลใหม่ 2 ฉบับ', options: { body: undefined } })
  })

  it('shows something for a push it cannot read, as browsers insist', async () => {
    const worker = start()
    await worker.push('not JSON')
    await worker.push()
    expect(worker.shown()).toHaveLength(1)
    expect(worker.shown()[0]).toMatchObject({ title: 'New mail', options: { data: { uids: [], path: '/mail/inbox' } } })
  })

  it('opens the app when it is closed', async () => {
    const worker = start()
    await worker.click({ path: '/mail/inbox/7' })
    await worker.click(null)
    expect(worker.openWindow.mock.calls).toEqual([['/mail/inbox/7'], ['/mail/inbox']])
  })

  it('shows the mail in the window in use, without loading the page again', async () => {
    const window = (focused: boolean) => ({ focused, postMessage: vi.fn(), focus: vi.fn() })
    const [other, used] = [window(false), window(true)]
    const worker = start({ windows: [other, used] })
    await worker.click({ path: '/mail/inbox/7' })
    expect(used.postMessage).toHaveBeenCalledWith({ open: '/mail/inbox/7' })
    expect(used.focus).toHaveBeenCalledOnce()
    expect(other.focus).not.toHaveBeenCalled()
    expect(worker.openWindow).not.toHaveBeenCalled()
  })
})
