import { createECDH, randomBytes } from 'node:crypto'
import { expect, type Page } from '@playwright/test'
import { signInToMail, test, user } from './session'

// The small headless browser of the other tests blocks every notification; the full one does not.
test.use({ channel: 'chromium' })

/**
 * The test browser has no push service, so the page gets a made-up
 * subscription; the API, the service worker and its notifications are real.
 */
async function fakeSubscription(page: Page) {
  const device = createECDH('prime256v1')
  const keys = { p256dh: device.generateKeys().toString('base64url'), auth: randomBytes(16).toString('base64url') }
  await page.addInitScript((made) => {
    let current: object | null = null
    const endpoint = `https://fcm.googleapis.com/fcm/send/${crypto.randomUUID()}`
    const subscription = { endpoint, toJSON: () => ({ endpoint, keys: made }), unsubscribe: async () => ((current = null), true) }
    PushManager.prototype.subscribe = async () => (current = subscription) as unknown as PushSubscription
    PushManager.prototype.getSubscription = async () => current as PushSubscription | null
  }, keys)
}

/** Delivers a push to the page's service worker, as the browser does when one comes. */
async function deliverPush(page: Page, message: object) {
  const cdp = await page.context().newCDPSession(page)
  const registered = new Promise<string>((resolve) =>
    cdp.on('ServiceWorker.workerRegistrationUpdated', ({ registrations }) => registrations[0] && resolve(registrations[0].registrationId)),
  )
  await cdp.send('ServiceWorker.enable')
  const origin = new URL(page.url()).origin
  await cdp.send('ServiceWorker.deliverPushMessage', { origin, registrationId: await registered, data: JSON.stringify(message) })
}

// #28
test('a user turns on notifications of new mail, and the browser shows them', async ({ page, context }) => {
  await context.grantPermissions(['notifications'])
  await fakeSubscription(page)
  await signInToMail(page, user)
  await page.getByRole('button', { name: new RegExp(user) }).click()
  await page.getByRole('menuitem', { name: 'Notifications' }).click()
  const here = page.getByRole('dialog', { name: 'Notifications' }).getByRole('switch', { name: 'Notify me of new mail on this device' })
  const started = context.waitForEvent('serviceworker')
  await here.click()
  // On only once the API lists this browser under the ID the page works out.
  await expect(here).toBeChecked()

  // What the worker asks the browser to show: the browser's own list of them lags behind.
  const worker = await started
  await worker.evaluate(() => {
    const { registration } = self as unknown as { registration: ServiceWorkerRegistration }
    const show = registration.showNotification.bind(registration)
    const shown: string[] = []
    Object.assign(self, { shown })
    registration.showNotification = async (title, options) => {
      await show(title, options)
      shown.push(`${title}: ${options?.body}`)
    }
  })
  await deliverPush(page, { uid: 7, from: 'Bob', subject: 'Lunch?' })
  await expect.poll(() => worker.evaluate(() => (self as unknown as { shown: string[] }).shown)).toEqual(['Bob: Lunch?'])

  await here.click()
  await expect(here).not.toBeChecked()
})
