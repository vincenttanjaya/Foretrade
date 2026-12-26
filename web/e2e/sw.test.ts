// Runs the shipped service worker (public/sw.js) against a fake of the browser around it.
import { readFileSync } from 'node:fs'
import { describe, expect, it, vi } from 'vitest'

type Handler = (event: unknown) => void
type FakeClient = { focused: boolean; visibilityState: string; focus: () => Promise<FakeClient>; postMessage: (m: unknown, ports: MessagePort[]) => void; navigate: (url: string) => Promise<unknown> }

function worker({ clients = [] as FakeClient[], fetch = vi.fn(), search = '' } = {}) {
  const handlers: Record<string, Handler> = {}
  const shown: [string, NotificationOptions & Record<string, unknown>][] = []
  const self = {
    location: { href: `https://trade.test/sw.js${search}`, origin: 'https://trade.test' },
    addEventListener: (type: string, fn: Handler) => (handlers[type] = fn),
    skipWaiting: vi.fn(),
    clients: { claim: vi.fn(async () => {}), matchAll: vi.fn(async () => clients), openWindow: vi.fn(async () => null) },
    registration: {
      navigationPreload: { enable: vi.fn(async () => {}) },
      showNotification: vi.fn(async (title: string, options: NotificationOptions & Record<string, unknown>) => void shown.push([title, options])),
      pushManager: { subscribe: vi.fn() },
    },
  }
  const caches = new Proxy({}, { get: () => { throw new Error('the worker must not store anything') } })
  new Function('self', 'fetch', 'caches', readFileSync('public/sw.js', 'utf8'))(self, fetch, caches)
  /** Dispatches an event and waits for the work it extends; returns what it responded with. */
  async function fire(type: string, event: Record<string, unknown> = {}) {
    let work: unknown
    handlers[type]({ ...event, waitUntil: (p: unknown) => (work = p), respondWith: (p: unknown) => (work = p) })
    return (await work) as Response | undefined
  }
  return { self, shown, fetch, fire }
}

const push = (payload: unknown) => ({ data: { json: () => payload } })

describe('service worker', () => {
  it('shows a push with its urgency', async () => {
    const w = worker()
    await w.fire('push', push({ title: 'Paper · Liquidated · NVDA', body: 'Sold 3 NVDA', url: '/account', tag: 'liquidation:1', urgency: 'urgent' }))
    await w.fire('push', push({ title: 'Daily brief', body: 'Calm.', url: '/automations', tag: 'workflow:1', urgency: 'low' }))
    expect(w.shown[0]).toEqual(['Paper · Liquidated · NVDA', expect.objectContaining({ body: 'Sold 3 NVDA', tag: 'liquidation:1', requireInteraction: true, silent: false, data: { url: '/account' } })])
    expect(w.shown[0][1].vibrate).toBeTruthy()
    expect(w.shown[1][1]).toMatchObject({ silent: true, requireInteraction: false })
    expect(w.shown[1][1]).not.toHaveProperty('vibrate') // browsers refuse a silent one that vibrates
  })

  it('says when a message waited for the phone, once', async () => {
    const w = worker()
    const ago = (min: number) => String(Date.now() - min * 60_000)
    const msg = (sent: string, title = 'Close to liquidation · SOL') => push({ title, body: 'Paper', url: '/account', tag: 'a', urgency: 'urgent', sent, at: sent })
    await w.fire('push', msg(ago(1)))
    await w.fire('push', msg(ago(45)))
    await w.fire('push', msg(ago(45), 'Late · Close to liquidation · SOL')) // the server has said it
    await w.fire('push', msg(ago(3 * 24 * 60)))
    expect(w.shown.map(([title]) => title)).toEqual(['Close to liquidation · SOL', ...Array(3).fill('Late · Close to liquidation · SOL')])
    expect(w.shown.map(([, o]) => o.body)).toEqual(['Paper', expect.stringMatching(/^Arrived late: this is from .*\d{2}:\d{2}.*\.\nPaper$/), 'Paper', expect.stringMatching(/from \w+ \d+, /)])
  })

  it('always shows something, and never links off the app', async () => {
    const w = worker()
    await w.fire('push', { data: null })
    await w.fire('push', { data: { json: () => { throw new SyntaxError('cut short') } } })
    for (const url of ['https://evil.example/x', '//evil.example', 'javascript:alert(1)', undefined]) await w.fire('push', push({ title: 'x', url }))
    expect(w.shown.map(([, o]) => (o.data as { url: string }).url)).toEqual(['/?bell=open', '/?bell=open', '/', '/', '/', '/undefined'].map((u) => (u === '/undefined' ? expect.stringMatching(/^\//) : u)))
    expect(w.shown[0][0]).toBe('Foretrade')
  })

  const click = (url: string) => ({ notification: { close: vi.fn(), data: { url } } })
  const client = (over: Partial<FakeClient> = {}) => {
    const c: FakeClient = { focused: false, visibilityState: 'hidden', focus: vi.fn(async () => c), postMessage: vi.fn(), navigate: vi.fn(async () => ({})), ...over }
    return c
  }

  it('opens the page in the window that is there, without reloading it', async () => {
    const back = client()
    const front = client({ visibilityState: 'visible', postMessage: vi.fn((_, ports) => ports[0].postMessage('ok')) })
    const w = worker({ clients: [back, front] })
    const e = click('/trade/NVDA?x=1')
    await w.fire('notificationclick', e)
    expect(e.notification.close).toHaveBeenCalled()
    expect(front.postMessage).toHaveBeenCalledWith({ type: 'open', url: '/trade/NVDA?x=1' }, expect.anything())
    expect(front.navigate).not.toHaveBeenCalled()
    expect(w.self.clients.openWindow).not.toHaveBeenCalled()
  })

  it('loads the page when the app does not answer, and opens a window when there is none', async () => {
    const asleep = client()
    await worker({ clients: [asleep] }).fire('notificationclick', click('/account'))
    expect(asleep.navigate).toHaveBeenCalledWith('/account')

    const stuck = client({ navigate: vi.fn(async () => { throw new TypeError('not controlled') }) })
    const w = worker({ clients: [stuck] })
    await w.fire('notificationclick', click('/account'))
    expect(w.self.clients.openWindow).toHaveBeenCalledWith('/account')

    const none = worker()
    await none.fire('notificationclick', click('https://evil.example'))
    expect(none.self.clients.openWindow).toHaveBeenCalledWith('/')
  })

  it('serves pages from the network, and a small page when offline', async () => {
    const nav = (path: string) => ({ request: { mode: 'navigate', url: `https://trade.test${path}` }, preloadResponse: Promise.resolve(undefined) })
    const online = worker({ fetch: vi.fn(async () => new Response('app')) })
    expect(await (await online.fire('fetch', nav('/account')))!.text()).toBe('app')
    const offline = worker({ fetch: vi.fn(async () => { throw new TypeError('offline') }) })
    const page = (await offline.fire('fetch', nav('/account')))!
    expect(page.status).toBe(503)
    expect(await page.text()).toContain("You're offline")
    // Everything else is not its business: no answer from it at all.
    expect(await offline.fire('fetch', { request: { mode: 'cors', url: 'https://trade.test/api/portfolio' } })).toBeUndefined()
    expect(await offline.fire('fetch', nav('/api/portfolio/trades.csv'))).toBeUndefined()
    expect(offline.fetch).toHaveBeenCalledTimes(1)
  })

  it('tells the server a new address under the old one', async () => {
    const w = worker({ fetch: vi.fn(async () => new Response('{}')), search: '?api=http%3A%2F%2Flocalhost%3A8080' })
    const key = new Uint8Array([4, 251, 255]).buffer
    w.self.registration.pushManager.subscribe.mockResolvedValue({ toJSON: () => ({ endpoint: 'https://fcm.googleapis.com/new', keys: { p256dh: 'P', auth: 'A' } }) })
    await w.fire('pushsubscriptionchange', { oldSubscription: { endpoint: 'https://fcm.googleapis.com/old', options: { applicationServerKey: key } }, newSubscription: null })
    expect(w.self.registration.pushManager.subscribe).toHaveBeenCalledWith({ userVisibleOnly: true, applicationServerKey: key })
    const [url, init] = w.fetch.mock.calls[0]
    expect(url).toBe('http://localhost:8080/api/notifications/channels/push')
    expect(JSON.parse(init.body)).toEqual({ endpoint: 'https://fcm.googleapis.com/new', p256dh: 'P', auth: 'A', publicKey: 'BPv_', replaces: 'https://fcm.googleapis.com/old' })
  })
})
