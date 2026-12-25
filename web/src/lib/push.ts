// Notifications on this phone or browser, and the user's Telegram bot: the client of the contract's "Notification
// channels" beyond email and Lark, and this device's side of Web Push (public/sw.js is the other).
import { API_URL, ApiError, request } from './api'
import type { NotificationChannels } from './types'

type Reply = { channels: NotificationChannels }
export type TelegramChat = { id: string; name: string }

const BASE = '/api/notifications/channels'
export const pushApi = {
  subscribe: (body: { endpoint: string; p256dh: string; auth: string; publicKey: string; name?: string; replaces?: string }) =>
    request<Reply & { id: string }>('POST', `${BASE}/push`, body),
  removeDevice: (id: string) => request<Reply>('DELETE', `${BASE}/push/${encodeURIComponent(id)}`),
  saveTelegram: (body: { token?: string; chatId?: string }) => request<Reply>('PUT', `${BASE}/telegram`, body),
  findTelegram: () => request<Reply & { chats: TelegramChat[] }>('POST', `${BASE}/telegram/find`),
  removeTelegram: () => request<Reply>('DELETE', `${BASE}/telegram`),
}

/** Whether this browser can take notifications here, and if not, what stands in the way. */
export type PushSupport =
  | 'ok'
  | 'insecure' // the page is not on https (or localhost)
  | 'install' // iPhone and iPad: only from the Home Screen
  | 'denied' // the user said no; only the browser's settings undo it
  | 'unsupported'

const isIOS = () => /iPhone|iPad|iPod/.test(navigator.userAgent) || (/Macintosh/.test(navigator.userAgent) && navigator.maxTouchPoints > 1)
/** Opened from its icon on the home screen (or as a desktop app), not in a browser tab. */
export const installed = () =>
  !!window.matchMedia?.('(display-mode: standalone)').matches || (navigator as { standalone?: boolean }).standalone === true

export function pushSupport(): PushSupport {
  if (!window.isSecureContext) return 'insecure'
  if (isIOS() && !installed()) return 'install'
  if (!('serviceWorker' in navigator) || !('PushManager' in window) || !('Notification' in window)) return 'unsupported'
  return Notification.permission === 'denied' ? 'denied' : 'ok'
}

/** "iPhone, Safari": what the user knows this device by in the list. */
export function deviceName(ua = navigator.userAgent): string {
  const named = (list: string[][]) => list.find(([mark]) => ua.includes(mark))?.[1] // the first match: Chrome says Safari too
  const device = isIOS() && !/iP(hone|od)/.test(ua) ? 'iPad' : named([['iPhone', 'iPhone'], ['iPod', 'iPhone'], ['Android', 'Android'], ['Windows', 'Windows'], ['CrOS', 'Chromebook'], ['Macintosh', 'Mac'], ['Linux', 'Linux']]) ?? 'Device'
  const browser = named([['Edg', 'Edge'], ['OPR', 'Opera'], ['SamsungBrowser', 'Samsung Internet'], ['Firefox', 'Firefox'], ['FxiOS', 'Firefox'], ['CriOS', 'Chrome'], ['Chrome', 'Chrome'], ['Safari', 'Safari']])
  return [device, browser].filter(Boolean).join(', ')
}

// What this browser subscribed as. The browser keeps the subscription itself; this says whose it is.
type Stored = { id: string; endpoint: string; publicKey: string; userId: string }
const KEY = 'push-device'
function stored(): Stored | null {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) ?? 'null') as Stored | null
    return v && typeof v.id === 'string' && typeof v.endpoint === 'string' ? v : null
  } catch {
    return null
  }
}
function store(v: Stored | null) {
  try {
    if (v) localStorage.setItem(KEY, JSON.stringify(v))
    else localStorage.removeItem(KEY)
  } catch {
    // storage blocked: notifications work, but this page can't tell which device in the list it is
  }
}
/** This browser's id in the list of devices; null when it takes no notifications. */
export const thisDevice = () => stored()?.id ?? null

const register = () =>
  navigator.serviceWorker.register(/^https?:/.test(API_URL) ? `/sw.js?api=${encodeURIComponent(API_URL)}` : '/sw.js', { updateViaCache: 'none' })

function keyBytes(base64url: string) {
  const s = atob(base64url.replace(/-/g, '+').replace(/_/g, '/'))
  return Uint8Array.from(s, (c) => c.charCodeAt(0))
}

/** Subscribes this browser under the server's key and tells the server. */
async function subscribe(reg: ServiceWorkerRegistration, publicKey: string, userId: string, replaces?: string) {
  const options = { userVisibleOnly: true, applicationServerKey: keyBytes(publicKey) }
  let sub: PushSubscription
  try {
    sub = await reg.pushManager.subscribe(options)
  } catch (err) {
    // Subscribed under a key the server has since lost: a browser holds one at a time.
    const old = await reg.pushManager.getSubscription()
    if (!old) throw err
    await old.unsubscribe()
    sub = await reg.pushManager.subscribe(options)
  }
  const { endpoint, keys } = sub.toJSON()
  const res = await pushApi.subscribe({ endpoint: endpoint!, p256dh: keys!.p256dh, auth: keys!.auth, publicKey, ...(replaces ? { replaces } : { name: deviceName() }) })
  store({ id: res.id, endpoint: endpoint!, publicKey, userId })
  return res.channels
}

/** Turns notifications on for this browser. Call it straight from a click: browsers ask for permission only then. */
export async function enablePush(publicKey: string, userId: string): Promise<NotificationChannels> {
  const permission = await Notification.requestPermission()
  if (permission !== 'granted') {
    throw new ApiError(0, 'permission', permission === 'denied' ? 'Notifications are blocked for this site.' : 'Your browser asked for permission and did not get it. Try again, then choose Allow.')
  }
  await register()
  const reg = await navigator.serviceWorker.ready
  try {
    return await subscribe(reg, publicKey, userId)
  } catch (err) {
    if (err instanceof ApiError) throw err
    throw new ApiError(0, 'push_service', "This browser couldn't reach its notification service. Private windows and some browsers block it.")
  }
}

/** Forgets this browser's subscription, whether or not the server hears of it: a push to it then finds nobody. */
async function drop() {
  store(null)
  const reg = await navigator.serviceWorker?.getRegistration()
  await (await reg?.pushManager?.getSubscription())?.unsubscribe()
}

/** Takes a device off the list; this browser also lets go of its own subscription. */
export async function removeDevice(id: string): Promise<NotificationChannels> {
  const { channels } = await pushApi.removeDevice(id)
  if (id === thisDevice()) await drop().catch(() => {})
  return channels
}

/** Signing out on a device ends its notifications: whoever holds it next must not read them. Never holds sign-out up. */
export async function leaveDevice() {
  const mine = stored()
  if (!mine) return
  await Promise.race([Promise.allSettled([pushApi.removeDevice(mine.id), drop()]), new Promise((done) => setTimeout(done, 3000))])
}

/** Keeps the server's address for this browser right: browsers change it, and some say so to nobody. */
export async function syncDevice(userId: string) {
  if (!('serviceWorker' in navigator) || !window.isSecureContext) return
  const mine = stored()
  if (mine && mine.userId !== userId) await drop() // the last one to use this browser
  if (installed() || mine) await register() // also the offline page
  if (!mine || mine.userId !== userId) return
  const reg = await navigator.serviceWorker.ready
  const sub = await reg.pushManager?.getSubscription()
  if (sub?.endpoint === mine.endpoint) return
  if (Notification.permission !== 'granted') {
    await leaveDevice()
    return
  }
  try {
    await subscribe(reg, mine.publicKey, userId, mine.endpoint)
  } catch (err) {
    if (err instanceof ApiError && (err.status === 404 || err.status === 409)) await drop() // removed from another device, or the server's key changed
  }
}
