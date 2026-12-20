/*
 * The service worker of new-mail notifications (#28). It only shows them and
 * opens the mail they are about: it caches nothing and handles no requests.
 * The page registers it when the user turns notifications on (src/push.ts);
 * the notifier (backend/internal/notify) sends {uid, from, subject}, without
 * from and subject if the user hides them.
 */
const TAG = 'new-mail'
const INBOX = '/mail/inbox'
// The app's own language setting is out of a worker's reach.
const WORDS = navigator.language.startsWith('th')
  ? { one: 'มีเมลใหม่', many: (n) => `มีเมลใหม่ ${n} ฉบับ`, noSubject: '(ไม่มีหัวเรื่อง)' }
  : { one: 'New mail', many: (n) => `${n} new messages`, noSubject: '(no subject)' }

self.addEventListener('install', () => self.skipWaiting())
// One at a time: pushes that come together would not see, nor count, each other.
let turn = Promise.resolve()
self.addEventListener('push', (event) => {
  const message = read(event.data)
  turn = turn.catch(() => undefined).then(() => show(message))
  event.waitUntil(turn)
})
self.addEventListener('notificationclick', (event) => {
  event.notification.close()
  event.waitUntil(open(event.notification.data?.path ?? INBOX))
})

function read(data) {
  try {
    return data?.json() ?? {}
  } catch {
    return {}
  }
}

/**
 * One notification for all the mail since the app was last looked at (the page
 * clears it then). Browsers insist that every push shows something.
 */
async function show({ uid, from, subject }) {
  const shown = await self.registration.getNotifications({ tag: TAG })
  const uids = [...new Set([...shown.flatMap((notification) => notification.data?.uids ?? []), ...(uid ? [uid] : [])])]
  // Safari keeps the old one next to a new one with the same tag.
  shown.forEach((notification) => notification.close())
  const single = uids.length <= 1
  const latest = from && `${from}: ${subject || WORDS.noSubject}`
  await self.registration.showNotification(single ? from || WORDS.one : WORDS.many(uids.length), {
    body: single ? from && (subject || WORDS.noSubject) : latest,
    icon: '/icon-192.png',
    tag: TAG,
    renotify: true,
    data: { uids, path: single && uid ? `${INBOX}/${uid}` : INBOX },
  })
}

/** Shows the mail in the app if it is open, which keeps a message being written; else opens it. */
async function open(path) {
  const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true })
  const app = windows.find((client) => client.focused) ?? windows[0]
  if (!app) {
    return self.clients.openWindow(path)
  }
  app.postMessage({ open: path })
  return app.focus()
}
