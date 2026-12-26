// A browser that can take notifications, for the component and unit tests: jsdom has none of it.
import { vi } from 'vitest'

export function fakePush({ permission = 'default' as NotificationPermission, answer = 'granted' as NotificationPermission, ua = 'Mozilla/5.0 (Windows NT 10.0) Chrome/140.0 Safari/537.36', standalone = false, secure = true } = {}) {
  const state = { endpoint: null as string | null, made: 0, worker: new EventTarget() }
  const subscription = () =>
    state.endpoint && {
      endpoint: state.endpoint,
      toJSON: () => ({ endpoint: state.endpoint, keys: { p256dh: 'P', auth: 'A' } }),
      unsubscribe: vi.fn(async () => { state.endpoint = null; return true }),
    }
  const pushManager = {
    getSubscription: vi.fn(async () => subscription()),
    subscribe: vi.fn(async () => { state.endpoint ??= `https://fcm.googleapis.com/fcm/send/${++state.made}`; return subscription() }),
  }
  const registration = { pushManager }
  const serviceWorker = Object.assign(state.worker, { register: vi.fn(async () => registration), ready: Promise.resolve(registration), getRegistration: vi.fn(async () => registration) })
  const notification = { permission, requestPermission: vi.fn(async () => (notification.permission = answer)) }
  vi.stubGlobal('isSecureContext', secure)
  vi.stubGlobal('PushManager', class {})
  vi.stubGlobal('Notification', notification)
  vi.stubGlobal('navigator', { userAgent: ua, maxTouchPoints: 0, standalone, serviceWorker, language: 'en-US' })
  return { state, pushManager, serviceWorker, notification }
}

export const IPHONE = 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1'
