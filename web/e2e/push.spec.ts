// Account → Notifications on the phone: this device, Telegram, what is sent and when; and the real service worker.
import { expect, expectAccessible, expectNoHorizontalScroll, test, type Page } from './fixtures'
import { WEB_URL } from './mock-api'

const card = (page: Page) => page.locator('.card').filter({ has: page.getByRole('heading', { name: 'Alerts outside the app' }) })

/** A push service that says yes: the browser's own needs the internet. */
async function stubPushService(page: Page) {
  await page.context().grantPermissions(['notifications'], { origin: WEB_URL })
  await page.addInitScript(() => {
    Object.defineProperty(Notification, 'permission', { get: () => 'granted' }) // the headless shell says "denied" even when it is granted
    const key = 'e2e-push-endpoint'
    const subscription = (endpoint: string) => ({
      endpoint,
      toJSON: () => ({ endpoint, keys: { p256dh: 'P', auth: 'A' } }),
      unsubscribe: async () => (localStorage.removeItem(key), true),
    })
    PushManager.prototype.getSubscription = async () => {
      const e = localStorage.getItem(key)
      return e ? (subscription(e) as unknown as PushSubscription) : null
    }
    PushManager.prototype.subscribe = async () => {
      const e = localStorage.getItem(key) ?? `https://fcm.googleapis.com/fcm/send/${crypto.randomUUID()}`
      localStorage.setItem(key, e)
      return subscription(e) as unknown as PushSubscription
    }
  })
}

test('turns notifications on for this device, tests them, picks what is sent and removes it', { tag: '@mobile' }, async ({ page }) => {
  await stubPushService(page)
  await page.goto('/account')
  const settings = card(page)
  await settings.getByRole('button', { name: 'Turn on for this device' }).click()
  await expect(settings.getByText('Notifications are on for this device.')).toBeVisible()
  const devices = settings.getByRole('list', { name: 'Devices' })
  await expect(devices.getByRole('listitem')).toHaveCount(1)
  await devices.getByRole('button', { name: /^Send a test to/ }).click()
  await expect(devices.getByText(/^Sent: the push service took it/)).toBeVisible()

  await settings.getByText('What to send: everything').click()
  await settings.getByRole('checkbox', { name: 'Everything' }).click()
  await expect(settings.getByRole('checkbox', { name: 'My positions and stops' })).toBeChecked()
  await settings.getByRole('checkbox', { name: 'Alerts I set' }).click()
  await expect(settings.getByText('What to send: My positions and stops')).toBeVisible()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)

  await page.reload() // the device knows itself again
  await expect(settings.getByText('this device', { exact: true })).toBeVisible()
  await devices.getByRole('button', { name: /^Remove/ }).click()
  await expect(settings.getByRole('button', { name: 'Turn on for this device' })).toBeVisible()
})

test('signing out ends this device\'s notifications', async ({ page }) => {
  await stubPushService(page)
  await page.goto('/account')
  await card(page).getByRole('button', { name: 'Turn on for this device' }).click()
  await expect(card(page).getByText('this device', { exact: true })).toBeVisible()
  const removed = page.waitForRequest((r) => r.method() === 'DELETE' && r.url().includes('/api/notifications/channels/push/'))
  await page.getByRole('button', { name: 'Account menu' }).click()
  await page.getByRole('button', { name: 'Log out' }).click()
  await removed
  await expect(page).toHaveURL(/\/login/)
  await expect.poll(() => page.evaluate(() => localStorage.getItem('e2e-push-endpoint'))).toBeNull()
})

test('connects a Telegram bot in three steps and keeps quiet hours', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/account')
  const settings = card(page)
  await settings.getByLabel('Bot token').fill('1234567890:AAHmockmockmockmockmockmockmockwxyz')
  await settings.getByRole('button', { name: 'Check token' }).click()
  await expect(settings.getByRole('link', { name: 'Open @foretrade_test_bot' })).toHaveAttribute('href', /^https:\/\/t\.me\/foretrade_test_bot\?start=/)
  await settings.getByRole('button', { name: 'Find my chat' }).click()
  await expect(settings.getByText(/Nothing has arrived yet/)).toBeVisible()
  await expectNoHorizontalScroll(page)
  await settings.getByRole('button', { name: 'Find my chat' }).click()
  await expect(settings.getByRole('checkbox', { name: 'Message me on Telegram' })).toBeChecked()
  await expect(settings.getByText('AAHmock')).toHaveCount(0)

  await settings.getByRole('checkbox', { name: 'Quiet hours' }).click()
  await expect(settings.getByText(/Nothing arrives from 22:00 to 07:00 .*, except urgent ones/)).toBeVisible()
  await settings.getByLabel('To', { exact: true }).fill('06:30')
  await settings.getByRole('button', { name: 'Save hours' }).click()
  await expect(settings.getByText(/The rest waits until 06:30/)).toBeVisible()
  await expectNoHorizontalScroll(page)
})

test.describe('on an iPhone, in Safari', () => {
  test.use({ userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1' })
  test('explains the Home Screen first', { tag: '@mobile' }, async ({ page }) => {
    await page.goto('/account')
    await expect(card(page).getByText(/then Add to Home Screen/)).toBeVisible()
    await expect(card(page).getByRole('button', { name: 'Turn on for this device' })).toHaveCount(0)
    await expectNoHorizontalScroll(page)
  })
})

test('is installable: a manifest with its icons', async ({ page, request }) => {
  await page.goto('/')
  const href = await page.locator('link[rel="manifest"]').getAttribute('href')
  const manifest = await (await request.get(new URL(href!, WEB_URL).href)).json()
  expect(manifest).toMatchObject({ name: 'Foretrade', display: 'standalone', start_url: '/today' })
  for (const src of [...manifest.icons.map((i: { src: string }) => i.src), '/apple-touch-icon.png', '/badge-96.png']) {
    const icon = await request.get(new URL(src, WEB_URL).href)
    expect(icon.headers()['content-type'], src).toBe('image/png')
  }
})

/** The worker's global, as far as the test below reaches into it. */
type Worker = {
  registration: ServiceWorkerRegistration
  WindowClient: { prototype: { focus(): Promise<unknown> } }
  dispatchEvent(e: Event): boolean
  shown?: NotificationOptions & { title: string }
}

test.describe('the service worker', () => {
  test.use({ allowedErrors: [/ERR_INTERNET_DISCONNECTED|status of 503/] })

  test('shows a push, opens its page without a reload, and has a page for offline', async ({ page, context }) => {
    await stubPushService(page)
    await page.goto('/account')
    const cdp = await context.newCDPSession(page)
    const registered = new Promise<string>((resolve) =>
      cdp.on('ServiceWorker.workerRegistrationUpdated', ({ registrations }) => registrations[0] && resolve(registrations[0].registrationId)),
    )
    await cdp.send('ServiceWorker.enable')
    await card(page).getByRole('button', { name: 'Turn on for this device' }).click()
    await expect(card(page).getByText('this device', { exact: true })).toBeVisible()
    const worker = context.serviceWorkers()[0] ?? (await context.waitForEvent('serviceworker'))

    // The headless shell has no system notifications: keep what the worker would show.
    await worker.evaluate(() => {
      const sw = self as unknown as Worker
      sw.registration.showNotification = async (title, options) => void (sw.shown = { title, ...options })
    })
    await cdp.send('ServiceWorker.deliverPushMessage', {
      origin: WEB_URL,
      registrationId: await registered,
      data: JSON.stringify({ title: 'Paper · Stop loss hit · SOL', body: 'Sold 12.4 SOL at $118.20', url: '/trade/SOL', tag: 'stop_loss:1', urgency: 'urgent' }),
    })
    await expect.poll(() => worker.evaluate(() => (self as unknown as Worker).shown)).toMatchObject({ title: 'Paper · Stop loss hit · SOL', body: 'Sold 12.4 SOL at $118.20', tag: 'stop_loss:1', requireInteraction: true })

    await page.evaluate(() => ((window as { stayed?: boolean }).stayed = true))
    await worker.evaluate(async () => {
      const sw = self as unknown as Worker
      sw.WindowClient.prototype.focus = async function () { return this } // browsers want a real click for it
      let work: unknown
      sw.dispatchEvent(Object.assign(new Event('notificationclick'), { notification: { close() {}, data: sw.shown?.data }, waitUntil: (p: unknown) => (work = p) }))
      await work
    })
    await expect(page).toHaveURL('/trade/SOL')
    await expect(page.getByRole('heading', { level: 1, name: 'Solana' })).toBeVisible() // loaded, before the network goes
    expect(await page.evaluate(() => (window as { stayed?: boolean }).stayed)).toBe(true)

    await context.setOffline(true)
    await page.goto('/account')
    await expect(page.getByRole('heading', { name: "You're offline" })).toBeVisible()
    expect(await page.evaluate(() => caches.keys())).toEqual([]) // nothing is kept on the device
    await context.setOffline(false)
    await page.getByRole('link', { name: 'Try again' }).click()
    await expect(card(page)).toBeVisible()
  })
})
