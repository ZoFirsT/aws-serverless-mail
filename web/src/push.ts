import { ApiError, type ApiClient } from './api/client'
import { DEVICES_PATH } from './api/queries'

/**
 * This browser's part of new-mail notifications (#28): the permission, the
 * service worker that shows them (public/sw.js) and the subscription, which
 * is where the push service delivers them to.
 */

const WORKER = '/sw.js'
/** Whose notifications this browser shows, as it may have more than one user. */
const USER_KEY = 'aws-serverless-mail.push-user'
/** The API's device ID is this much of the SHA-256 of the endpoint (backend/internal/store/push.go). */
const DEVICE_ID_BYTES = 16

/** `install`: an iPhone or iPad, which allows it only from the Home Screen. */
export type PushSupport = 'ready' | 'blocked' | 'install' | 'none'

function onAppleTouchDevice(): boolean {
  // An iPad says it is a Mac, but no Mac has a touch screen.
  return /iPhone|iPad|iPod/.test(navigator.userAgent) || (/Macintosh/.test(navigator.userAgent) && navigator.maxTouchPoints > 1)
}

export function pushSupport(): PushSupport {
  if (!('serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window)) {
    return onAppleTouchDevice() ? 'install' : 'none'
  }
  return Notification.permission === 'denied' ? 'blocked' : 'ready'
}

async function worker(): Promise<ServiceWorkerRegistration | undefined> {
  return 'serviceWorker' in navigator ? navigator.serviceWorker.getRegistration() : undefined
}

/** The ID this browser has in the list of devices, if it is subscribed. */
export async function thisDeviceId(): Promise<string | null> {
  const subscription = await (await worker())?.pushManager?.getSubscription()
  if (!subscription) {
    return null
  }
  const sum = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(subscription.endpoint))
  return Array.from(new Uint8Array(sum, 0, DEVICE_ID_BYTES), (byte) => byte.toString(16).padStart(2, '0')).join('')
}

/** What the API needs to know of a device (POST /api/settings/notifications/devices). */
export interface DeviceRequest {
  readonly endpoint: string
  readonly p256dh: string
  readonly auth: string
  readonly name: string
}

/** Asks the user. Call it straight from a click: Safari does not ask at any other time. */
export async function askPermission(): Promise<boolean> {
  return (await Notification.requestPermission()) === 'granted'
}

/** Subscribes this browser, once the user allowed it. */
export async function subscribe(publicKey: string, userId: string): Promise<DeviceRequest> {
  try {
    await navigator.serviceWorker.register(WORKER)
    const { pushManager } = await navigator.serviceWorker.ready
    // A subscription from before may be another user's, or for an old key.
    await (await pushManager.getSubscription())?.unsubscribe()
    const { endpoint, keys } = (await pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: publicKey })).toJSON()
    localStorage.setItem(USER_KEY, userId)
    return { endpoint: endpoint ?? '', p256dh: keys?.p256dh ?? '', auth: keys?.auth ?? '', name: deviceName() }
  } catch (error) {
    throw new ApiError(0, 'push_failed', error instanceof Error ? error.message : 'cannot subscribe')
  }
}

async function clearShown(): Promise<void> {
  const shown = (await (await worker())?.getNotifications?.()) ?? []
  shown.forEach((notification) => notification.close())
}

/** Ends the subscription and clears what is shown. */
export async function unsubscribe(): Promise<void> {
  await (await (await worker())?.pushManager?.getSubscription())?.unsubscribe()
  await clearShown()
}

/** Turns this browser off for good, while there is still a token to tell the API. */
export async function forgetThisDevice(api: ApiClient): Promise<void> {
  const id = await thisDeviceId()
  // If the API does not hear of it, the notifier finds out from the push service.
  await Promise.allSettled([id && api.send('DELETE', `${DEVICES_PATH}/${id}`), unsubscribe()])
}

/** Clears the notifications whenever the app is looked at, so the next one counts only what came since. */
export function clearWhenLookedAt(): () => void {
  const look = () => {
    if (document.visibilityState === 'visible') {
      // A notification that stays is no harm.
      clearShown().catch(() => undefined)
    }
  }
  look()
  window.addEventListener('focus', look)
  document.addEventListener('visibilitychange', look)
  return () => {
    window.removeEventListener('focus', look)
    document.removeEventListener('visibilitychange', look)
  }
}

/**
 * After someone signed in: the notifications of whoever used this browser
 * before are not theirs to see, nor those of nobody knows whom.
 */
export async function keepOnlyFor(userId: string): Promise<void> {
  if (localStorage.getItem(USER_KEY) !== userId) {
    await unsubscribe()
    localStorage.removeItem(USER_KEY)
  }
}

/** Calls open with the path of a notification the user chose while the app was open. */
export function onNotificationOpened(open: (path: string) => void): () => void {
  if (!('serviceWorker' in navigator)) {
    return () => undefined
  }
  const { serviceWorker } = navigator
  const listener = ({ data }: MessageEvent<{ open?: unknown } | null>) => {
    if (typeof data?.open === 'string' && data.open.startsWith('/mail/')) {
      open(data.open)
    }
  }
  serviceWorker.addEventListener('message', listener)
  return () => serviceWorker.removeEventListener('message', listener)
}

/** The first that matches: most browsers also name the ones they are made from. */
const BROWSERS: readonly [RegExp, string][] = [
  [/Edg/, 'Edge'],
  [/OPR/, 'Opera'],
  [/Firefox|FxiOS/, 'Firefox'],
  [/Chrome|CriOS/, 'Chrome'],
  [/Safari|AppleWebKit/, 'Safari'],
]
const SYSTEMS: readonly [RegExp, string][] = [
  [/iPhone/, 'iPhone'],
  [/iPad/, 'iPad'],
  [/Android/, 'Android'],
  [/Windows/, 'Windows'],
  [/CrOS/, 'ChromeOS'],
  [/Linux/, 'Linux'],
]

/** Tells a person's devices apart: "Safari, iPhone". */
export function deviceName(agent = navigator.userAgent): string {
  const find = (list: readonly [RegExp, string][]) => list.find(([pattern]) => pattern.test(agent))?.[1]
  const system = find(SYSTEMS) ?? (/Macintosh/.test(agent) ? (onAppleTouchDevice() ? 'iPad' : 'Mac') : undefined)
  return [find(BROWSERS) ?? 'Browser', system].filter(Boolean).join(', ')
}
