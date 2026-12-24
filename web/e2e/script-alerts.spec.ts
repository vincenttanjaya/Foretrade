import { expect, expectAccessible, expectNoHorizontalScroll, test } from './fixtures'
import { API_URL } from './mock-api'

/** What a sender does: a POST from elsewhere, with no session and no Origin. */
async function send(address: string, message: unknown) {
  const token = new URL(address).pathname.split('/').pop()
  const text = typeof message === 'string'
  return fetch(`${API_URL}/api/hooks/alerts/${token}`, {
    method: 'POST', headers: { 'Content-Type': text ? 'text/plain' : 'application/json' }, body: text ? message : JSON.stringify(message),
  })
}

test('a private address turns script alerts into signals, and a signal into a ticket the user confirms', { tag: '@mobile' }, async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  await page.goto('/signals')
  await page.getByRole('button', { name: 'Script alerts' }).click()
  await expect(page).toHaveURL(/\/signals\?tab=alerts$/)
  await expect(page.getByText('No signals yet')).toBeVisible()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)

  await page.getByRole('button', { name: 'Create my address' }).click()
  const field = page.getByLabel('Address to paste')
  await expect(field).toHaveValue(/^https:\/\/trade\.example\.com\/api\/hooks\/alerts\/fth_[\w-]{43}$/)
  await expect(field).toBeFocused()
  const address = await field.inputValue()
  await page.getByRole('button', { name: 'Copy address' }).click()
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(address)

  await page.getByRole('button', { name: 'Send a test' }).click()
  await expect(page.getByText('Read as: Buy NVDA.')).toBeVisible()
  await expect(page.getByRole('article', { name: 'Buy NVDA, test' })).toBeVisible()

  // The user's own message inside a sender's details, one that can't be read, and one Foretrade doesn't list.
  const inner = JSON.stringify({ symbol: 'TSLAUSDT', action: 'sell', price: '402.5' })
  expect(await (await send(address, { event: 'fired', alert: { note: inner } })).json()).toEqual({ status: 'ok' })
  expect(await (await send(address, { event: 'fired', text: '<img src=x onerror=alert(1)>' })).json()).toEqual({ status: 'not_understood' })
  expect(await (await send(address, { symbol: 'GME', exchange: 'NYSE', action: 'buy' })).json()).toEqual({ status: 'unknown_symbol' })
  await page.reload()
  await expect(page.getByRole('article', { name: 'Buy NYSE:GME' })).toContainText('Not in Foretrade')
  const lost = page.getByRole('article', { name: 'Not understood' })
  await expect(lost.getByRole('region', { name: 'Message as received' })).toContainText('<img src=x onerror=alert(1)>')
  await expect(page.getByLabel('Address to paste')).toHaveCount(0) // shown once
  await page.waitForLoadState('networkidle')
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)

  await page.getByRole('article', { name: 'Sell TSLA' }).getByRole('link', { name: 'Open ticket' }).click()
  await expect(page).toHaveURL(/\/trade\/TSLA\?side=sell$/)
  await expect(page.getByRole('group', { name: 'Side' }).getByRole('button', { name: 'Sell' })).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByLabel('Amount (USD)')).toHaveValue('') // nothing ordered: the user sizes and sends it
})

test('replacing or deleting the address turns the old one off', async ({ page }) => {
  await page.goto('/signals?tab=alerts')
  await page.getByRole('button', { name: 'Create my address' }).click()
  const field = page.getByLabel('Address to paste')
  const first = await field.inputValue()

  await page.getByRole('button', { name: 'Replace address' }).click()
  await page.getByRole('dialog', { name: 'Replace your address?' }).getByRole('button', { name: 'Replace address' }).click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(field).not.toHaveValue(first)
  await expect(field).toBeFocused()
  const second = await field.inputValue()
  expect((await send(first, 'x')).status).toBe(404)
  expect((await send(second, { symbol: 'BTC', action: 'buy' })).status).toBe(200)

  await page.getByRole('button', { name: 'Delete address' }).click()
  await page.keyboard.press('Escape') // changed my mind
  await expect(page.getByRole('button', { name: 'Delete address' })).toBeFocused()
  await page.getByRole('button', { name: 'Delete address' }).click()
  await page.getByRole('dialog', { name: 'Delete your address?' }).getByRole('button', { name: 'Delete address' }).click()
  await expect(page.getByRole('button', { name: 'Create my address' })).toBeVisible()
  expect((await send(second, { symbol: 'BTC', action: 'buy' })).status).toBe(404)
})
