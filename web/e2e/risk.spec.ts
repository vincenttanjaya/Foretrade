import { API_URL } from './mock-api'
import { expect, expectAccessible, expectNoHorizontalScroll, httpError, test, type Page } from './fixtures'

const whatIf = (page: Page) => page.getByRole('region', { name: 'What if' })
const buy = async (page: Page, symbol: string, notional: number) =>
  expect((await page.request.post(`${API_URL}/api/orders`, { data: { symbol, side: 'buy', notional } })).ok()).toBe(true)
/** A perp paper account with three chip stocks, a coin and a stock too new to play. */
async function chips(page: Page) {
  expect((await page.request.post(`${API_URL}/api/portfolio/reset`, { data: { mode: 'perp' } })).ok()).toBe(true)
  for (const [symbol, usd] of [['NVDA', 300_000], ['AMD', 200_000], ['TSM', 60_000], ['BTC', 80_000]] as const) await buy(page, symbol, usd)
}

test('the worst past days, what moves together and what a move or a trade would change', { tag: '@mobile' }, async ({ page }) => {
  await chips(page)
  await page.goto('/risk')
  await expect(page.getByText(/^4 positions, about 1\.\d separate bets\. NVDA, AMD, TSM move together: \d+% of your risk\.$/)).toBeVisible()
  await expect(page.getByText(/^The worst day since .* It ends in a liquidation; \$[\d,]+ more collateral would have prevented it\.$/)).toBeVisible()

  const days = page.getByRole('region', { name: 'Worst past days' })
  await expect(days.getByRole('listitem')).toHaveCount(5)
  await expect(days.getByText(/^Liquidated\. \$[\d,]+ more collateral would have kept it\.$/).first()).toBeVisible()
  await days.getByText('Mar 16, 2020').click()
  await expect(days.getByRole('row', { name: /^NVDA −?-?1\d\.\d%/ })).toBeVisible()
  await days.getByRole('button', { name: 'While closed' }).click()
  await expect(days.getByText('Weekend of Aug 3, 2024')).toBeVisible()
  await expect(page.getByText(/^With half of \w+ closed/)).toBeVisible()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)

  await whatIf(page).getByRole('button', { name: 'Everything −5%, coins −10%' }).click()
  await expect(page).toHaveURL(/\/risk\?chips=-5&stocks=-5&coins=-10&other=-5$/)
  await expect(whatIf(page).getByText(/^This move comes to/)).toBeVisible()
  await expect(whatIf(page).getByText('Not liquidated.')).toBeVisible()
  await whatIf(page).getByRole('button', { name: 'No move' }).click()

  await whatIf(page).getByLabel('Market of the trade').fill('mu')
  await whatIf(page).getByLabel('Market of the trade').press('Enter')
  await whatIf(page).getByLabel('Position size').fill('150000')
  await expect(whatIf(page).getByRole('row', { name: /^Worst past day -?\$/ })).toBeVisible()
  await expect(whatIf(page).getByRole('row', { name: /^Move that liquidates it \d+\.\d% \d+\.\d%$/ })).toBeVisible()
  await expect(page).toHaveURL(/\/risk\?symbol=MU&size=150000$/)
  for (const el of await whatIf(page).getByRole('slider').all()) expect((await el.boundingBox())!.height).toBeGreaterThanOrEqual(44)
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
})

test('the trade ticket asks what the order does to the risk, and nothing is opened', { tag: '@mobile' }, async ({ page }) => {
  await chips(page)
  await page.goto('/trade/NVDA')
  await page.getByRole('button', { name: 'Manual', exact: true }).click()
  await page.getByLabel('Order size (USD)').fill('50000')
  await page.getByRole('link', { name: 'What does this do to my risk?' }).click()
  await expect(page).toHaveURL(/\/risk\?book=paper&symbol=NVDA&size=50000/)
  await expect(whatIf(page).getByRole('table')).toBeVisible()
  await expect(whatIf(page).getByText(/Nothing is opened from here\.$/)).toBeVisible()
  await expectNoHorizontalScroll(page)
})

test('a real account is a page of its own, marked and never added to paper', { tag: '@mobile' }, async ({ page }) => {
  await chips(page)
  expect((await page.request.post(`${API_URL}/api/live/accounts`, { data: { venue: 'popdex', address: `0x${'a1'.repeat(20)}`, label: 'Main' } })).ok()).toBe(true)
  await page.goto('/risk')
  const accounts = page.getByRole('group', { name: 'Account' })
  await expect(accounts.getByRole('button', { name: 'Paper account' })).toHaveAttribute('aria-pressed', 'true')
  await accounts.getByRole('button', { name: 'Main' }).click()
  await expect(page).toHaveURL(/\/risk\?book=/)
  await expect(page.getByText(/^read-only, read /)).toBeVisible()
  await expect(page.getByText(/^3 positions, .* SMSN/)).toBeVisible()
  await expect(page.getByText(/AMD, TSM/)).toHaveCount(0) // only paper holds them
  await expect(page.getByRole('heading', { name: 'Not in the past days' })).toBeVisible() // NEWCO has no page here
  await whatIf(page).getByLabel('Market of the trade').fill('AMD')
  await whatIf(page).getByLabel('Market of the trade').press('Enter')
  await expect(whatIf(page).getByText(/your real account is only read\.$/)).toBeVisible()
  await expect(whatIf(page).getByRole('link', { name: /on paper$/ })).toHaveCount(0)
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
})

test.describe('what cannot be answered says why', () => {
  test.use({ allowedErrors: [httpError(400)] })
  test('an empty account still tries a trade, and an unknown market is refused', async ({ page }) => {
    expect((await page.request.post(`${API_URL}/api/portfolio/reset`, { data: { mode: 'perp' } })).ok()).toBe(true)
    await page.goto('/risk')
    await expect(page.getByRole('heading', { name: 'Nothing is open' })).toBeVisible()
    await page.goto('/risk?symbol=NOPE')
    await expect(whatIf(page).getByRole('alert')).toContainText('Unknown symbol.')
    await page.goto('/risk?symbol=NVDA&size=20000')
    await expect(whatIf(page).getByRole('row', { name: /^Worst past day — -\$/ })).toBeVisible()
  })
})
