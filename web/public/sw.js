// Foretrade's service worker: it shows notifications, opens what they point to, and has a small page for when the
// phone is offline. It stores nothing: no API data and no copy of the app, so it can never show an old price or an old
// version. src/lib/push.ts registers it; e2e/sw.test.ts runs it.
const HOME = '/'
const API = new URL(self.location.href).searchParams.get('api') ?? '' // only when the API is on another origin (development)

self.addEventListener('install', () => self.skipWaiting())
self.addEventListener('activate', (event) => {
  event.waitUntil(Promise.all([self.clients.claim(), self.registration.navigationPreload?.enable()]))
})

/** Only a page of this app, whatever the message says. */
function page(url) {
  try {
    const u = new URL(String(url), self.location.origin)
    return u.origin === self.location.origin ? u.pathname + u.search + u.hash : HOME
  } catch {
    return HOME
  }
}

const LATE = 10 * 60_000
/** A message that waited for this phone (off, or out of reach) says so: an old "close to liquidation" must not read as new. */
function late(m) {
  if (!m.title || !(Date.now() - Number(m.sent) > LATE) || String(m.title).startsWith('Late · ')) return m // the server has said it already
  const at = new Date(Number(m.at) || Number(m.sent))
  const time = at.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
  const day = at.toDateString() === new Date().toDateString() ? '' : `${at.toLocaleDateString([], { month: 'short', day: 'numeric' })}, `
  return { ...m, title: `Late · ${m.title}`, body: `Arrived late: this is from ${day}${time}.\n${m.body ?? ''}` }
}

self.addEventListener('push', (event) => {
  let m = {}
  try {
    m = late(event.data?.json() ?? {})
  } catch {
    // not ours, or cut short: still say something, since a browser stops delivering to a worker that stays silent
  }
  event.waitUntil(
    self.registration.showNotification(m.title || 'Foretrade', {
      body: m.body || (m.title ? '' : 'Something new in your notifications.'),
      tag: m.tag || undefined,
      icon: '/icon-192.png',
      badge: '/badge-96.png',
      silent: m.urgency === 'low',
      requireInteraction: m.urgency === 'urgent',
      ...(m.urgency === 'urgent' ? { vibrate: [200, 100, 200, 100, 200] } : {}),
      data: { url: m.title ? page(m.url) : '/?bell=open' },
    }),
  )
})

self.addEventListener('notificationclick', (event) => {
  event.notification.close()
  event.waitUntil(open(page(event.notification.data?.url ?? HOME)))
})

/** In the window that is already open, without reloading it (a half-written message stays); else in a new one. */
async function open(url) {
  const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true })
  const client = windows.find((c) => c.focused) ?? windows.find((c) => c.visibilityState === 'visible') ?? windows[0]
  if (client) {
    try {
      const front = await client.focus()
      if (await told(front, url)) return
      if (await front.navigate(url)) return // an app that did not answer: asleep, or from before notifications
    } catch {
      // the window went away, or this worker may not steer it
    }
  }
  await self.clients.openWindow(url)
}

/** Asks the app to go to url; false when it does not answer within a second. */
function told(client, url) {
  return new Promise((resolve) => {
    const channel = new MessageChannel()
    const timer = setTimeout(() => resolve(false), 1000)
    channel.port1.onmessage = () => {
      clearTimeout(timer)
      resolve(true)
    }
    client.postMessage({ type: 'open', url }, [channel.port2])
  })
}

// The browser replaced this device's address: tell the server, or the messages stop. src/lib/push.ts does the same
// when the app opens, for browsers that never fire this.
self.addEventListener('pushsubscriptionchange', (event) => {
  event.waitUntil(renew(event))
})

async function renew(event) {
  const old = event.oldSubscription
  const key = old?.options?.applicationServerKey
  if (!old || !key) return
  const sub = event.newSubscription ?? (await self.registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key }))
  const { endpoint, keys } = sub.toJSON()
  await fetch(`${API}/api/notifications/channels/push`, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ endpoint, p256dh: keys.p256dh, auth: keys.auth, publicKey: base64url(key), replaces: old.endpoint }),
  })
}

const base64url = (buffer) =>
  btoa(String.fromCharCode(...new Uint8Array(buffer))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')

self.addEventListener('fetch', (event) => {
  // Pages only. Scripts, prices and everything else go straight to the network, as if this worker were not here.
  if (event.request.mode !== 'navigate' || /^\/(api|auth)\//.test(new URL(event.request.url).pathname)) return
  event.respondWith(
    (async () => {
      try {
        return (await event.preloadResponse) ?? (await fetch(event.request))
      } catch {
        return offline()
      }
    })(),
  )
})

const offline = () =>
  new Response(
    `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<meta name="theme-color" content="#F7F5F0" media="(prefers-color-scheme: light)"><meta name="theme-color" content="#0B0D12" media="(prefers-color-scheme: dark)">
<title>Offline · Foretrade</title><style>
:root{color-scheme:light dark;--bg:#f7f5f0;--text:#14161b;--muted:#62666f;--ink:#0f1b2d;--ink-fg:#fff}
@media (prefers-color-scheme:dark){:root{--bg:#0b0d12;--text:#ecedef;--muted:#8b91a0;--ink:#ecedef;--ink-fg:#0b0d12}}
body{margin:0;min-height:100dvh;display:grid;place-items:center;background:var(--bg);color:var(--text);font:16px/1.5 system-ui,sans-serif}
main{max-width:22rem;padding:2rem 1.5rem;text-align:center}h1{font-size:1.4rem;margin:0 0 .5rem}p{margin:0 0 1.5rem;color:var(--muted)}
a{display:inline-block;padding:.75rem 1.5rem;border-radius:.5rem;background:var(--ink);color:var(--ink-fg);text-decoration:none;font-weight:600}
</style><main><h1>You're offline</h1><p>Foretrade shows live prices only, so nothing is kept on this device. Your alerts and paper stops keep running on the server.</p><a href="">Try again</a></main></html>`,
    { status: 503, headers: { 'Content-Type': 'text/html; charset=utf-8', 'Content-Security-Policy': "default-src 'none'; style-src 'unsafe-inline'" } },
  )
