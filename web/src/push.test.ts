import { afterEach, describe, expect, it, vi } from 'vitest'
import { askPermission, deviceName, keepOnlyFor, onNotificationOpened, pushSupport, subscribe, thisDeviceId, unsubscribe } from './push'
import { ENDPOINT, fakePush, removePush } from './test/fakePush'

const IPHONE = 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1'
const MAC_SAFARI = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Safari/605.1.15'

function agent(userAgent: string, maxTouchPoints = 0) {
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(userAgent)
  Object.defineProperty(navigator, 'maxTouchPoints', { configurable: true, value: maxTouchPoints })
}

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  removePush()
  Reflect.deleteProperty(navigator, 'maxTouchPoints')
  localStorage.clear()
})

describe('pushSupport', () => {
  it('is ready where the browser has everything, unless the user blocked it', () => {
    fakePush()
    expect(pushSupport()).toBe('ready')
    fakePush({ permission: 'denied' })
    expect(pushSupport()).toBe('blocked')
  })

  it('asks iPhones and iPads to install the app, and knows a browser without it', () => {
    expect(pushSupport()).toBe('none')
    agent(IPHONE, 5)
    expect(pushSupport()).toBe('install')
    agent(MAC_SAFARI, 5)
    expect(pushSupport()).toBe('install')
    agent(MAC_SAFARI)
    expect(pushSupport()).toBe('none')
  })
})

describe('askPermission', () => {
  it('asks at once, within the click, and says what the user chose', async () => {
    const push = fakePush({ answer: 'denied' })
    const allowed = askPermission()
    expect(push.notification.requestPermission).toHaveBeenCalledOnce()
    expect(await allowed).toBe(false)

    fakePush({ answer: 'granted' })
    expect(await askPermission()).toBe(true)
  })
})

describe('subscribe', () => {
  it('subscribes with the platform key', async () => {
    const push = fakePush()

    const device = await subscribe('the-public-key', 'u1')

    expect(device).toMatchObject({ endpoint: ENDPOINT, p256dh: 'the-key', auth: 'the-secret' })
    expect(push.pushManager.subscribe).toHaveBeenCalledWith({ userVisibleOnly: true, applicationServerKey: 'the-public-key' })
  })

  it('ends a subscription from before, which may be another user’s', async () => {
    const push = fakePush({ permission: 'granted', subscribed: true })
    await subscribe('key', 'u1')
    expect(push.unsubscribed).toHaveBeenCalledOnce()
  })

  it('says so when the browser cannot subscribe', async () => {
    fakePush({ subscribeError: new DOMException('Registration failed', 'AbortError') })
    await expect(subscribe('key', 'u1')).rejects.toMatchObject({ code: 'push_failed' })
  })
})

describe('this browser’s subscription', () => {
  it('has the ID the API gives it', async () => {
    fakePush({ subscribed: true })
    // printf %s https://web.push.apple.com/abc | shasum -a 256 | cut -c1-32
    expect(await thisDeviceId()).toBe('3333140aac13e319742cc23ced811fe2')
  })

  it('has none before subscribing, or without service workers', async () => {
    expect(await thisDeviceId()).toBeNull()
    fakePush()
    expect(await thisDeviceId()).toBeNull()
  })

  it('ends with what it showed', async () => {
    const push = fakePush({ subscribed: true })
    await unsubscribe()
    expect(push.isSubscribed()).toBe(false)
    expect(push.shown.close).toHaveBeenCalledOnce()
  })

  it('ends when someone else signs in, and only then', async () => {
    const push = fakePush()
    await subscribe('key', 'u1')

    await keepOnlyFor('u1')
    expect(push.isSubscribed()).toBe(true)
    await keepOnlyFor('u2')
    expect(push.isSubscribed()).toBe(false)
  })

  it('ends when nobody knows whose it is', async () => {
    const push = fakePush({ subscribed: true })
    await keepOnlyFor('u1')
    expect(push.isSubscribed()).toBe(false)
  })
})

describe('onNotificationOpened', () => {
  it('opens mail, and nothing else a message may name', () => {
    const push = fakePush()
    const open = vi.fn()
    const stop = onNotificationOpened(open)

    for (const data of [{ open: '/mail/inbox/7' }, { open: 'https://example.com' }, { open: 7 }, null, 'text']) {
      push.say(data)
    }

    expect(open.mock.calls).toEqual([['/mail/inbox/7']])
    stop()
    expect(push.listeners.size).toBe(0)
  })

  it('does nothing without service workers', () => {
    expect(() => onNotificationOpened(vi.fn())()).not.toThrow()
  })
})

describe('deviceName', () => {
  const CHROME = 'AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0'
  it.each([
    [IPHONE, 'Safari, iPhone'],
    [MAC_SAFARI, 'Safari, Mac'],
    [`Mozilla/5.0 (Windows NT 10.0; Win64; x64) ${CHROME} Safari/537.36 Edg/143.0.0.0`, 'Edge, Windows'],
    [`Mozilla/5.0 (Linux; Android 10; K) ${CHROME} Mobile Safari/537.36`, 'Chrome, Android'],
    ['Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0', 'Firefox, Linux'],
    ['something new', 'Browser'],
  ])('names %s', (userAgent, name) => {
    expect(deviceName(userAgent)).toBe(name)
  })
})
