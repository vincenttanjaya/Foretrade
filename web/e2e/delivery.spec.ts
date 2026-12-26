// Account → Notifications: how each channel is doing, what a test came to, the daily "still running" message, and what a new password ends.
import type { NotificationChannels } from '../src/lib/types'
import { expect, expectAccessible, expectNoHorizontalScroll, test, type Page } from './fixtures'
import { API_URL } from './mock-api'

const card = (page: Page) => page.locator('.card').filter({ has: page.getByRole('heading', { name: 'Alerts outside the app' }) })
const min = (n: number) => new Date(Date.now() + n * 60_000).toISOString()

/** Two devices, Telegram and email on: one device and Telegram in trouble. */
async function troubled(page: Page) {
  await page.route(`${API_URL}/api/notifications/channels`, async (route) => {
    if (route.request().method() !== 'GET') return route.fallback()
    const res = await route.fetch()
    const { channels: c } = (await res.json()) as { channels: NotificationChannels }
    const h = { failedAt: null, error: null, failing: false, waiting: 0, nextTry: null, undelivered: 0 }
    c.push.devices = [
      { id: 'd1', name: 'iPhone', createdAt: min(-9000), sentAt: min(-1500), failedAt: min(-3), error: "The push service can't be reached." },
      { id: 'd2', name: 'Chrome on Windows', createdAt: min(-9000), sentAt: min(-12), failedAt: null, error: null },
    ]
    c.telegram = { ...c.telegram, enabled: true, token: '…wxyz', bot: 'foretrade_test_bot', chat: 'Sam', error: 'Telegram is busy.' }
    c.email.enabled = true
    c.health = {
      push: { ...h, sentAt: min(-12), waiting: 1, nextTry: min(2) },
      telegram: { sentAt: min(-1500), failedAt: min(-4), error: 'Telegram is busy.', failing: true, waiting: 3, nextTry: min(6), undelivered: 2 },
      email: { ...h, sentAt: min(-65) },
      lark: { ...h, sentAt: null },
    }
    await route.fulfill({ response: res, json: { channels: c } })
  })
  await page.route(`${API_URL}/api/notifications/channels/test`, (route) =>
    route.fulfill({ json: { email: 'sent', lark: 'off', telegram: 'Telegram is busy.', push: "Sent to 1 of 2 devices. iPhone: The push service can't be reached." } }),
  )
}

test('says how each channel is doing and what a test came to', { tag: '@mobile' }, async ({ page }) => {
  await troubled(page)
  await page.goto('/account#notifications')
  const settings = card(page)
  await expect(settings.getByRole('heading', { name: 'Alerts outside the app' })).toBeInViewport()
  await expect(settings.getByText(/^Not getting through, last tried 4m ago: Telegram is busy\.$/)).toBeVisible()
  await expect(settings.getByText('3 messages waiting. Next try in 6 min.')).toBeVisible()
  await expect(settings.getByText('2 messages in the last 14 days did not arrive. The bell has them.')).toBeVisible()
  await expect(settings.getByText('Last sent 1h ago.')).toBeVisible()

  await settings.getByRole('button', { name: 'Send a test', exact: true }).click()
  await expect(settings.getByRole('status', { name: 'Test result' }).getByRole('listitem')).toHaveText([
    "Your devices: Sent to 1 of 2 devices. iPhone: The push service can't be reached.",
    'Telegram: Telegram is busy.',
    'Email: sent',
  ])
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
})

test('a link to the settings stays with them while the card above still loads', { tag: '@mobile' }, async ({ page }) => {
  await page.route(`${API_URL}/api/position-watch`, async (route) => {
    await new Promise((done) => setTimeout(done, 1500))
    await route.fallback()
  })
  await page.goto('/account#notifications')
  const heading = card(page).getByRole('heading', { name: 'Alerts outside the app' })
  await expect(heading).toBeInViewport()
  await expect(page.getByText('Getting close to liquidation')).toBeAttached()
  await expect(heading).toBeInViewport()
})

test('the daily message is off until it is turned on, and stays on', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/account')
  const daily = card(page).getByRole('checkbox', { name: 'Tell me every day that Foretrade is running' })
  await expect(daily).not.toBeChecked()
  await daily.click()
  await expect(card(page).getByText(/One quiet message at 08:00/)).toBeVisible()
  await page.reload()
  await expect(daily).toBeChecked()
})

test('signing out the other sessions says it ends notifications elsewhere, and keeps this device', async ({ page }) => {
  const base = `${API_URL}/api/notifications/channels`
  const read = async () => ((await (await page.request.get(base)).json()) as { channels: NotificationChannels }).channels
  await page.goto('/account')
  await expect(card(page)).toBeVisible() // signed in, and the browser's own state is settled
  const { publicKey } = (await read()).push
  for (const name of ['This laptop', 'Lost phone']) {
    const res = await page.request.post(`${base}/push`, { data: { endpoint: `https://fcm.googleapis.com/fcm/send/${name.length}`, p256dh: 'P', auth: 'A', publicKey, name } })
    expect(res.ok()).toBe(true)
  }
  const mine = (await read()).push.devices.find((d) => d.name === 'This laptop')!.id
  await page.evaluate((id) => localStorage.setItem('push-device', JSON.stringify({ id, endpoint: 'mine', publicKey: '', userId: '' })), mine)

  await page.getByRole('button', { name: 'Sign out other sessions' }).click()
  const dialog = page.getByRole('dialog', { name: 'Sign out other sessions?' })
  await expect(dialog).toContainText('Other phones and browsers also stop getting your notifications')
  await dialog.getByRole('button', { name: 'Sign out others' }).click()
  await expect(page.getByText('Signed out 2 other sessions. Notifications ended on 1 other device.')).toBeVisible()
  expect((await read()).push.devices.map((d) => d.name)).toEqual(['This laptop'])
})
