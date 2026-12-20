import { vi } from 'vitest'

/** The ID the API gives the endpoint below: the first 16 bytes of its SHA-256. */
export const ENDPOINT = 'https://web.push.apple.com/abc'

interface FakePushOptions {
  readonly permission?: NotificationPermission
  /** What the user answers when asked. */
  readonly answer?: NotificationPermission
  readonly subscribed?: boolean
  readonly subscribeError?: Error
}

/** Gives jsdom the parts of Web Push that src/push.ts uses. Undo it with vi.unstubAllGlobals and removePush. */
export function fakePush({ permission = 'default', answer = 'granted', subscribed = false, subscribeError }: FakePushOptions = {}) {
  let current: { endpoint: string; unsubscribe: () => Promise<boolean>; toJSON: () => unknown } | null = null
  const unsubscribed = vi.fn()
  const subscription = (endpoint: string) => ({
    endpoint,
    unsubscribe: async () => {
      unsubscribed(endpoint)
      current = null
      return true
    },
    toJSON: () => ({ endpoint, keys: { p256dh: 'the-key', auth: 'the-secret' } }),
  })
  const pushManager = {
    getSubscription: vi.fn(async () => current),
    subscribe: vi.fn(async (_: PushSubscriptionOptionsInit) => {
      if (subscribeError) {
        throw subscribeError
      }
      current = subscription(ENDPOINT)
      return current
    }),
  }
  if (subscribed) {
    current = subscription(ENDPOINT)
  }
  const shown = { close: vi.fn() }
  const registration = { pushManager, getNotifications: vi.fn(async () => [shown]) }
  const listeners = new Set<(event: unknown) => void>()
  const serviceWorker = {
    register: vi.fn(async () => registration),
    getRegistration: vi.fn(async () => registration),
    ready: Promise.resolve(registration),
    addEventListener: (_: string, listener: (event: unknown) => void) => listeners.add(listener),
    removeEventListener: (_: string, listener: (event: unknown) => void) => listeners.delete(listener),
  }
  Object.defineProperty(navigator, 'serviceWorker', { configurable: true, value: serviceWorker })
  vi.stubGlobal('PushManager', class {})
  const notification = { permission, requestPermission: vi.fn(async () => (notification.permission = answer)) }
  vi.stubGlobal('Notification', notification)
  return {
    pushManager,
    notification,
    serviceWorker,
    shown,
    unsubscribed,
    isSubscribed: () => current !== null,
    /** A message from the service worker. */
    say: (data: unknown) => listeners.forEach((listener) => listener({ data })),
    listeners,
  }
}

export function removePush(): void {
  Reflect.deleteProperty(navigator, 'serviceWorker')
}
