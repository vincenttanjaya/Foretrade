// Notification channels in the mock API (contract "Notification channels"): email is "available" like a server with SES,
// Lark takes a custom-bot URL, a phone's subscription and a Telegram bot are kept per session. Nothing is ever sent.
import { randomUUID } from 'node:crypto'
import type { NotificationChannel, NotificationChannels, NotificationTopic, PushDevice, UpdateNotificationChannels } from '../src/lib/types'
import * as fx from '../src/test/fixtures'
import type { State } from './mock-api'

type Request = { s: State; id: string; body: unknown }
type Register = (method: string, path: string, handler: (r: Request) => unknown, status?: number) => void
type Fail = new (status: number, code: string, message: string) => Error

const states = new WeakMap<State, { channels: NotificationChannels; endpoints: Map<string, string>; looked: number }>()
const stateOf = (s: State) => {
  let v = states.get(s)
  if (!v) states.set(s, (v = { channels: fx.notificationChannels({ email: { enabled: false, address: fx.user.email, available: true } }), endpoints: new Map(), looked: 0 }))
  return v
}

const PUSH_HOST = /^(fcm\.googleapis\.com|updates\.push\.services\.mozilla\.com|web\.push\.apple\.com|[\w.-]+\.notify\.windows\.com)$/
const TOPICS: NotificationTopic[] = ['everything', 'positions', 'alerts', 'signals', 'reviews']
const hm = /^([01]\d|2[0-3]):[0-5]\d$/

/** A new password, or signing out the others: every device but the one that asked stops getting notifications. */
export function endOtherDevices(s: State, keep: unknown) {
  const { channels: { push }, endpoints } = stateOf(s)
  const kept = push.devices.filter((d) => d.id === keep)
  const ended = push.devices.length - kept.length
  push.devices = kept
  for (const [endpoint, owner] of endpoints) if (owner !== keep) endpoints.delete(endpoint)
  return ended
}

export function registerPush(on: Register, Fail: Fail) {
  const bad = (message: string) => new Fail(400, 'bad_request', message)
  const base = '/api/notifications/channels'

  on('GET', base, ({ s }) => ({ channels: stateOf(s).channels }))
  on('PUT', base, ({ s, body }) => {
    const b = body as UpdateNotificationChannels
    const c = structuredClone(stateOf(s).channels)
    if (b.larkWebhook !== undefined) {
      if (b.larkWebhook && !/^https:\/\/open\.(larksuite\.com|feishu\.cn)\/open-apis\/bot\/v2\/hook\/[^/?#\s]+$/.test(b.larkWebhook))
        throw bad('Paste the webhook URL of a Lark custom bot (https://open.larksuite.com/open-apis/bot/v2/hook/…).')
      c.lark.webhook = b.larkWebhook ? b.larkWebhook.replace(/hook\/.*?(.{0,4})$/, 'hook/…$1') : null
    }
    if (b.larkSecret !== undefined) c.lark.signed = !!b.larkSecret
    if (b.email !== undefined) c.email.enabled = b.email
    if (b.lark !== undefined) c.lark.enabled = b.lark
    if (c.lark.enabled && !c.lark.webhook) throw bad("Add your Lark bot's webhook URL to turn Lark on.")
    if (b.telegram !== undefined) {
      if (b.telegram && !c.telegram.chat) throw bad('Connect your Telegram bot to turn Telegram on.')
      c.telegram.enabled = b.telegram
    }
    for (const [ch, p] of Object.entries(b.prefs ?? {})) {
      const cur = c.prefs[ch as NotificationChannel]
      if (!cur) throw bad(`Unknown channel "${ch}".`)
      if (p?.topics) {
        const unknown = p.topics.find((t) => !TOPICS.includes(t))
        if (unknown) throw bad(`Unknown topic "${unknown}".`)
        if (!p.topics.length) throw bad('Choose at least one kind of notification, or turn the channel off.')
        cur.topics = p.topics.includes('everything') ? ['everything'] : TOPICS.filter((t) => p.topics!.includes(t))
      }
      if (p?.digest !== undefined) cur.digest = p.digest
    }
    if (b.alive !== undefined) c.alive!.enabled = b.alive
    if (b.quiet) {
      c.quiet = { ...c.quiet, ...b.quiet }
      if (!hm.test(c.quiet.from) || !hm.test(c.quiet.to)) throw bad('Quiet hours need a start and an end, as HH:MM.')
      if (c.quiet.from === c.quiet.to) throw bad('Quiet hours need an end that differs from their start.')
      c.alive!.timeZone = c.quiet.timeZone
    }
    stateOf(s).channels = c
    return { channels: c }
  })
  on('POST', `${base}/test`, ({ s, body }) => {
    const c = stateOf(s).channels
    const { device } = body as { device?: string }
    const say = (isOn: boolean) => (isOn ? 'sent' : 'off')
    if (device) return { email: 'off', lark: 'off', telegram: 'off', push: say(c.push.devices.some((d) => d.id === device)) }
    return { email: say(c.email.enabled), lark: say(c.lark.enabled), push: say(c.push.devices.length > 0), telegram: say(c.telegram.enabled) }
  })

  on('POST', `${base}/push`, ({ s, body }) => {
    const b = body as { endpoint: string; p256dh: string; auth: string; publicKey: string; name?: string; replaces?: string }
    const st = stateOf(s)
    const { push } = st.channels
    if (!URL.canParse(b.endpoint) || !b.endpoint.startsWith('https://') || !PUSH_HOST.test(new URL(b.endpoint).host) || !b.p256dh || !b.auth)
      throw bad("This browser's push address can't be used.")
    if (b.publicKey !== push.publicKey) throw new Fail(409, 'conflict', "This server's push key changed. Reload the page and turn notifications on again.")
    const known = st.endpoints.get(b.endpoint) ?? (b.replaces ? st.endpoints.get(b.replaces) : undefined)
    if (!known && b.replaces) throw new Fail(404, 'not_found', 'not found')
    const id = known ?? randomUUID()
    if (b.replaces) st.endpoints.delete(b.replaces)
    st.endpoints.set(b.endpoint, id)
    const old = push.devices.find((d) => d.id === id)
    const device: PushDevice = { id, name: b.name || old?.name || 'Browser', createdAt: old?.createdAt ?? new Date().toISOString(), sentAt: old?.sentAt ?? null, error: null }
    push.devices = old ? push.devices.map((d) => (d.id === id ? device : d)) : [...push.devices, device]
    return { id, channels: st.channels }
  })
  on('DELETE', `${base}/push/:id`, ({ s, id }) => {
    const st = stateOf(s)
    if (!st.channels.push.devices.some((d) => d.id === id)) throw new Fail(404, 'not_found', 'not found')
    st.channels.push.devices = st.channels.push.devices.filter((d) => d.id !== id)
    for (const [endpoint, owner] of st.endpoints) if (owner === id) st.endpoints.delete(endpoint)
    return { channels: st.channels }
  })

  const off = { available: true, enabled: false, token: null, bot: null, startUrl: null, chat: null, error: null }
  const connect = (s: State, chat: string) => {
    const c = stateOf(s).channels
    c.telegram = { ...c.telegram, enabled: true, chat, startUrl: null }
    return c
  }
  on('PUT', `${base}/telegram`, ({ s, body }) => {
    const { token, chatId } = body as { token?: string; chatId?: string }
    const st = stateOf(s)
    if (token) {
      if (!/^\d{6,}:[\w-]{30,}$/.test(token)) throw bad('Paste the whole token @BotFather gave you. It looks like 1234567890:AAH…')
      st.looked = 0
      st.channels.telegram = { ...off, token: `…${token.slice(-4)}`, bot: 'foretrade_test_bot', startUrl: 'https://t.me/foretrade_test_bot?start=MOCKCODE' }
    }
    if (chatId) {
      if (!st.channels.telegram.token) throw bad("Paste your bot's token first.")
      if (!/^-?\d+$/.test(chatId)) throw bad('A chat ID is a number, like 123456789 or -1001234567890.')
      connect(s, 'Sam')
    }
    return { channels: st.channels }
  })
  on('POST', `${base}/telegram/find`, ({ s }) => {
    const st = stateOf(s)
    if (!st.channels.telegram.token) throw bad("Paste your bot's token first.")
    return { channels: st.looked++ ? connect(s, 'Sam') : st.channels, chats: [] } // the hello "arrives" after the first look
  })
  on('DELETE', `${base}/telegram`, ({ s }) => {
    const c = stateOf(s).channels
    c.telegram = off
    return { channels: c }
  })
}
