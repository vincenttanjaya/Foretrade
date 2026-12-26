import { API_URL } from './mock-api'
import { expect, expectAccessible, expectNoHorizontalScroll, test, type Page } from './fixtures'

const row = (page: Page, label: string) => page.locator('dt', { hasText: label }).locator('xpath=following-sibling::dd')

/** Puts the signed-in account on perp exchange rules without the dialog. */
async function perpAccount(page: Page) {
  expect((await page.request.post(`${API_URL}/api/portfolio/reset`, { data: { mode: 'perp' } })).ok()).toBe(true)
}

test('a reset switches to perp exchange rules, and a 20× stock order shows its cost before it fills', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/account')
  await page.getByRole('button', { name: 'Reset portfolio' }).click()
  const dialog = page.getByRole('dialog', { name: 'Reset to a fresh $100,000?' })
  await expect(dialog.getByRole('radio', { name: /^Standard/ })).toBeChecked()
  await dialog.getByRole('radio', { name: /^Perp exchange rules/ }).check()
  await dialog.getByRole('button', { name: 'Reset portfolio' }).click()
  await expect(page.getByRole('heading', { name: 'Margin and funding' })).toBeVisible()
  await expect(page.getByRole('meter', { name: 'Margin ratio' })).toHaveAttribute('aria-valuenow', '0')

  await page.goto('/trade/NVDA')
  await page.getByRole('button', { name: 'Manual', exact: true }).click()
  const slider = page.getByRole('slider', { name: 'Leverage' })
  await expect(slider).toHaveValue('5')
  await slider.focus()
  await page.keyboard.press('End') // to the cap, from the keyboard
  await expect(slider).toHaveValue('20')

  await page.getByLabel('Order size (USD)').fill('400000')
  await expect(row(page, 'Margin needed')).toHaveText('$29,992.00')
  await expect(row(page, 'Est. fee (0.032%)')).toHaveText('$128.00')
  await expect(row(page, 'Est. funding per day')).toHaveText(/^You pay \$/)
  await expect(row(page, 'Account liquidated at')).toHaveText(/^NVDA \$[\d,.]+ \(-21\.7%\)$/)
  await expect(page.getByText(/A real venue checks all the time/)).toBeVisible()
  await expectNoHorizontalScroll(page)
  await page.getByRole('button', { name: 'Confirm buy (paper)' }).click()
  await expect(page.getByRole('status').filter({ hasText: /^Bought [\d,.]+ NVDA/ })).toBeVisible()
  await expect(page.getByText('Long · 20×')).toBeVisible()

  await page.goto('/account')
  await expect(page.getByRole('meter', { name: 'Margin ratio' })).toHaveAttribute('aria-valuenow', '18')
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
})

test('funding shows in the total, the payments and P&L by source', async ({ page }) => {
  await perpAccount(page)
  expect((await page.request.post(`${API_URL}/api/orders`, { data: { symbol: 'NVDA', side: 'buy', notional: 100_000, leverage: 10 } })).ok()).toBe(true)
  expect((await page.request.post(`${API_URL}/__e2e/funding`, { data: { rate: 0.0001 } })).ok()).toBe(true) // $99,980.00 × 0.01%
  await page.goto('/account')
  const card = page.locator('.card', { has: page.getByRole('heading', { name: 'Margin and funding' }) })
  await expect(card).toContainText('$10.00')
  await card.getByText('Latest funding payments').click()
  await expect(card.getByRole('list', { name: 'Funding payments' }).getByRole('listitem')).toHaveCount(1)
  await expect(page.getByText('Funding', { exact: true }).first()).toBeVisible()
})

test('a position without a live price says that liquidation is paused', { tag: '@mobile' }, async ({ page }) => {
  await perpAccount(page)
  for (const symbol of ['NVDA', 'BTC'])
    expect((await page.request.post(`${API_URL}/api/orders`, { data: { symbol, side: 'buy', notional: 50_000, leverage: 5 } })).ok()).toBe(true)
  const account = await (await page.request.get(`${API_URL}/api/portfolio`)).json()
  Object.assign(account.portfolio.perp, { unpriced: ['NVDA'], liquidationPaused: { symbols: ['NVDA'], since: '2026-01-02T08:30:00Z' } })
  await page.route(`${API_URL}/api/portfolio`, (r) => r.fulfill({ json: account }))
  await page.goto('/account')
  await expect(page.getByRole('alert').filter({ hasText: 'Liquidation is paused since' })).toContainText('There is no live price for NVDA.')
  await expect(page.getByText(/% · liquidation paused$/)).toBeVisible()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
})

test('the ticket refuses an order past the margin, and a stock without a perpetual says why', async ({ page }) => {
  await perpAccount(page)
  const order = (data: object) => page.request.post(`${API_URL}/api/orders`, { data })
  expect((await order({ symbol: 'NVDA', side: 'buy', notional: 600_000, leverage: 5 })).status()).toBe(400)

  await page.goto('/trade/NVDA')
  await page.getByRole('button', { name: 'Manual', exact: true }).click()
  await page.getByLabel('Order size (USD)').fill('600000')
  await expect(page.getByText(/^Not enough margin\. The most you can buy at 5× is about \$/)).toBeVisible()
  await expect(page.getByRole('button', { name: 'Confirm buy (paper)' })).toBeDisabled()

  await page.goto('/trade/6501.T')
  await page.getByRole('button', { name: 'Manual', exact: true }).click()
  await expect(page.getByText(/^6501\.T has no perpetual here/)).toBeVisible()
  await expect(page.getByRole('slider', { name: 'Leverage' })).toHaveCount(0)
})

test('a stock only PopDEX lists trades with leverage at its prices', { tag: '@mobile' }, async ({ page }) => {
  await perpAccount(page)
  await page.goto('/trade/AVGO')
  await expect(page.getByRole('heading', { name: 'Broadcom' })).toBeVisible()
  await expect(page.getByText('AVGO · PopDEX perp')).toBeVisible()
  await expect(page.getByRole('region', { name: 'Perpetual futures' })).toContainText('Perps · PopDEX')
  await page.getByRole('button', { name: 'Manual', exact: true }).click()
  await expect(page.getByText('up to 20×')).toBeVisible() // a contract of its own: no estimate
  await page.getByLabel('Order size (USD)').fill('10000')
  await expect(row(page, 'Est. fee (0.032%)')).toHaveText('$3.20')
  await expect(page.getByText(/Paper fills use the fresh PopDEX perp mark/)).toBeVisible()
  await expectNoHorizontalScroll(page)
  await page.getByRole('button', { name: 'Confirm buy (paper)' }).click()
  await expect(page.getByRole('status').filter({ hasText: /^Bought [\d,.]+ AVGO/ })).toBeVisible()
})

test("the chat's trade card shows the leverage it will fill at, and the user can change it", { tag: '@mobile' }, async ({ page }) => {
  await perpAccount(page)
  await page.goto('/')
  await page.getByRole('textbox', { name: 'Message the agent' }).fill('Buy some BTC?')
  await page.keyboard.press('Enter')
  const slider = page.getByRole('slider', { name: 'Leverage' })
  await expect(slider).toHaveValue('5')
  await expect(page.getByText(/^Takes \$[\d,.]+ of margin\./)).toBeVisible()
  await slider.focus()
  await page.keyboard.press('ArrowLeft')
  await page.keyboard.press('ArrowLeft')
  await expect(slider).toHaveValue('3')
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  await page.getByRole('button', { name: 'Confirm buy (paper)' }).click()
  await expect(page.getByText(/^Filled [\d.]+ BTC @/).first()).toBeVisible()
  await page.goto('/account')
  await expect(page.getByText('Long · 3×')).toBeVisible()
})
