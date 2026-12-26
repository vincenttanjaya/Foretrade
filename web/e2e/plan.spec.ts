import { API_URL } from './mock-api'
import { expect, expectAccessible, expectNoHorizontalScroll, httpError, test, type Page } from './fixtures'

const shots = process.env.PLAN_SHOTS // a folder: keep a picture of each state, light and dark
async function shot(page: Page, name: string) {
  if (!shots) return
  for (const colorScheme of ['light', 'dark'] as const) {
    await page.evaluate((t) => void (document.documentElement.dataset.theme = t), colorScheme)
    await page.waitForTimeout(250) // colour transitions
    await page.screenshot({ path: `${shots}/${name}-${page.viewportSize()!.width}-${colorScheme}.png` })
  }
  await page.evaluate(() => void (document.documentElement.dataset.theme = 'light'))
}
const post = async (page: Page, path: string, data: unknown) => expect((await page.request.post(`${API_URL}${path}`, { data })).ok()).toBe(true)
const rule = (key: string, mode: 'remind' | 'stop', value: number) => ({ key, mode, value, unit: 'pct', losses: 0 })
const saveRules = async (page: Page, ...rules: ReturnType<typeof rule>[]) =>
  expect((await page.request.put(`${API_URL}/api/plan/rules`, { data: { timeZone: 'Asia/Jakarta', rules } })).ok()).toBe(true)
async function manual(page: Page, symbol = 'NVDA') {
  await page.goto(`/trade/${symbol}`)
  await page.getByRole('button', { name: 'Manual', exact: true }).click()
}
/** Every control a thumb has to hit inside `within`. */
async function expectTouchable(page: Page, within: string) {
  const small = await page.locator(`${within} :is(button, input, select, a, summary)`).evaluateAll((els) =>
    els.flatMap((el) => {
      const box = (el.closest('label') ?? el).getBoundingClientRect()
      return box.width > 0 && box.height < 43.5 ? [`${el.tagName} ${el.textContent?.trim() || el.getAttribute('aria-label')}: ${box.height}`] : []
    }),
  )
  expect(small).toEqual([])
}

test('rules are set from the account page, and a looser one waits for tomorrow', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/account')
  await page.getByRole('link', { name: 'Set my rules' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'My rules' })).toBeVisible()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  await shot(page, 'rules-empty')

  await page.getByRole('group', { name: 'Daily loss limit' }).getByRole('button', { name: 'Stop me' }).click()
  await page.getByRole('group', { name: 'Cool-down after losses' }).getByRole('button', { name: 'Remind me' }).click()
  await page.getByRole('group', { name: 'Risk per trade' }).getByRole('button', { name: 'Remind me' }).click()
  await expect(page.getByText('3 changes count as soon as you save.')).toBeVisible()
  await expectNoHorizontalScroll(page)
  await expectTouchable(page, 'form')
  await shot(page, 'rules-edit')
  await page.getByRole('button', { name: 'Save rules' }).click()
  await expect(page.getByText('Saved. Your rules count from now.')).toBeVisible()

  const limit = page.getByLabel('Daily loss limit, percent')
  await limit.fill('8')
  await expect(page.getByText('Looser than now, so it counts from tomorrow.')).toBeVisible()
  await page.getByRole('button', { name: 'Save rules' }).click()
  await expect(page.getByText(/^Until .* the old one stands: 3%, stop me\.$/)).toBeVisible()
  await limit.scrollIntoViewIfNeeded()
  await shot(page, 'rules-waiting')
  await page.reload()
  await expect(limit).toHaveValue('8')
  await expect(page.getByText(/the old one stands: 3%, stop me/)).toBeVisible()
})

test('the ticket works out the size from the risk, and a reminder needs a tick', { tag: '@mobile' }, async ({ page }) => {
  await saveRules(page, rule('totalLeverage', 'remind', 0.1), rule('dayLoss', 'stop', 3), rule('earnings', 'remind', 24))
  await post(page, '/__e2e/plan', { dayLoss: 1200 })
  await manual(page)
  await expect(page.getByText(/^\$[\d,]+ left$/)).toBeVisible()
  await page.getByLabel('Lose at most, in percent of your equity').fill('1')
  await page.getByRole('button', { name: /^Stop at .* 1\.5 average days/ }).click()
  await expect(page.getByLabel('Amount (USD)')).not.toHaveValue('')
  await expect(page.getByText(/ at your stop, .* of it fees and slippage/)).toBeVisible()

  const confirm = page.getByRole('button', { name: 'Confirm buy (paper)' })
  const reminder = page.getByRole('checkbox', { name: /Your limit is 0\.1×/ })
  await expect(reminder).toBeVisible()
  await expect(confirm).toBeDisabled()
  await expectNoHorizontalScroll(page)
  await reminder.scrollIntoViewIfNeeded()
  await shot(page, 'ticket-reminder')
  await expectTouchable(page, 'section:has(> div > h3:text-is("Risk"))')
  await reminder.check()
  await confirm.click()
  await expect(page.getByRole('status').filter({ hasText: /^Bought [\d,.]+ NVDA/ })).toBeVisible()

  await page.goto('/account/rules')
  await expect(page.getByText('Buy NVDA · Total leverage')).toBeVisible()
  await page.getByText('Buy NVDA · Total leverage').scrollIntoViewIfNeeded()
  await shot(page, 'past-rules')
})

test('a day past its limit takes no new risk, and closing still works', { tag: '@mobile' }, async ({ page }) => {
  await saveRules(page, rule('dayLoss', 'stop', 3))
  await post(page, '/__e2e/plan', { dayLoss: 4000 })
  await manual(page, 'ETH') // the seeded account holds ETH long
  await expect(page.getByText(/^Nothing new until /)).toBeVisible()
  await page.getByLabel('Amount (USD)').fill('500')
  await expect(page.getByText(/^You are down \$4,000 today and your limit is 3%/)).toBeVisible()
  await expect(page.getByRole('button', { name: 'Confirm buy (paper)' })).toBeDisabled()
  await page.getByText(/^You are down/).scrollIntoViewIfNeeded()
  await shot(page, 'ticket-blocked')

  await page.getByRole('button', { name: /^Sell/ }).first().click()
  const sell = page.getByRole('button', { name: 'Confirm sell (paper)' })
  await expect(sell).toBeEnabled()
  await sell.click()
  await expect(page.getByRole('status').filter({ hasText: /^Sold [\d,.]+ ETH/ })).toBeVisible()
})

test('a limit reached earlier holds the day, though the money is back', { tag: '@mobile' }, async ({ page }) => {
  await saveRules(page, rule('dayLoss', 'stop', 3))
  await post(page, '/__e2e/plan', { dayLoss: -40, reached: new Date().toISOString() })
  await manual(page, 'ETH')
  await expect(page.getByText(/^You reached this limit at /)).toBeVisible()
  await page.getByLabel('Amount (USD)').fill('500')
  await expect(page.getByText(/A limit stays reached, so nothing new until tomorrow/)).toBeVisible()
  await expect(page.getByRole('button', { name: 'Confirm buy (paper)' })).toBeDisabled()
  await page.getByText(/A limit stays reached/).scrollIntoViewIfNeeded()
  await expectNoHorizontalScroll(page)
  await shot(page, 'ticket-latched')
  await page.getByRole('button', { name: /^Sell/ }).first().click()
  await expect(page.getByRole('button', { name: 'Confirm sell (paper)' })).toBeEnabled()
})

test('my rules say which of them the real accounts break', { tag: '@mobile' }, async ({ page }) => {
  await saveRules(page, rule('dayLoss', 'stop', 3), rule('stopRequired', 'remind', 0), rule('positions', 'remind', 5))
  const at = new Date().toISOString()
  await post(page, '/__e2e/plan', {
    real: [
      { id: 'a1', name: 'Main', venue: 'binance', syncedAt: at, unread: '', day: { pnl: -412.4, estimated: true, note: '' }, week: { pnl: null, estimated: false, note: 'The price of ETH when it began isn’t known here.' },
        findings: [
          { key: 'dayLoss', mode: 'stop', level: 'broken', text: 'Down about $412 today, past your limit of 3% ($360).' },
          { key: 'stopRequired', mode: 'remind', level: 'unknown', text: 'If ETH has a stop isn’t visible here.' },
          { key: 'positions', mode: 'remind', level: 'ok', text: '1 open position, limit 5.' },
        ] },
      { id: 'a2', name: 'Old account', venue: 'import', syncedAt: null, unread: 'This account comes from a file, so what you hold and did since isn’t known here.', day: { pnl: null, estimated: false, note: '' }, week: { pnl: null, estimated: false, note: '' }, findings: [] },
    ],
  })
  await page.goto('/account/rules')
  const main = page.getByRole('region', { name: 'Main' })
  await expect(main.getByText(/^Down about \$412 today/)).toBeVisible()
  await expect(main.getByText('1 rule is kept')).toBeVisible()
  await expect(page.getByRole('region', { name: 'Old account' }).getByText(/^Not checked\./)).toBeVisible()
  await expect(page.getByText(/can’t hold back an order on your exchange/)).toBeVisible()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  await main.scrollIntoViewIfNeeded()
  await shot(page, 'real-rules')
})

test('at 20× the ticket says when liquidation comes before the stop', { tag: '@mobile' }, async ({ page }) => {
  await post(page, '/api/portfolio/reset', { mode: 'perp' })
  await manual(page)
  await page.getByRole('slider', { name: 'Leverage' }).focus()
  await page.keyboard.press('End')
  await page.getByLabel('Order size (USD)').fill('1000000')
  await page.getByLabel('Stop loss').fill('150')
  const warning = page.getByText(/^At 20× a [\d.]+% fall liquidates the whole account\. Your stop is .*% away, so it would be liquidated first\.$/)
  await expect(warning).toBeVisible()
  await warning.scrollIntoViewIfNeeded()
  await shot(page, 'ticket-liquidation')
})

test('the sizer answers for an account elsewhere without offering to trade it', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/account/rules')
  await page.getByRole('button', { name: 'Another account' }).click()
  await page.getByLabel('Equity (USD)').fill('2500')
  await page.getByLabel('Leverage (×)').fill('20')
  await page.getByRole('button', { name: /2 average days/ }).click()
  await expect(page.getByText(/^At 20× a [\d.]+% fall ends this position\. Your stop is 6% away/)).toBeVisible()
  await expect(page.getByText('Calculation only')).toBeVisible()
  await expect(page.getByRole('link', { name: /ticket$/ })).toHaveCount(0)
  await expectNoHorizontalScroll(page)
  await page.getByText('Calculation only').scrollIntoViewIfNeeded()
  await shot(page, 'sizer-elsewhere')
})

test.describe('the trade card in chat', () => {
  test.use({ allowedErrors: [httpError(409)] })
  test('shows the rule that refused it and goes on with a tick', async ({ page }) => {
    // The seeded account holds one position already.
    await saveRules(page, rule('positions', 'remind', 1))
    await page.goto('/')
    await page.getByLabel('Message the agent').fill('Should I buy BTC here?')
    await page.keyboard.press('Enter')
    const confirm = page.getByRole('button', { name: 'Confirm buy (paper)' })
    await confirm.click()
    const tick = page.getByRole('checkbox', { name: 'This would be open position number 2. Your limit is 1.' })
    await expect(tick).toBeVisible()
    await expect(confirm).toBeDisabled()
    await shot(page, 'chat-card')
    await tick.check()
    await confirm.click()
    await expect(page.getByText(/^Filled .* BTC/).first()).toBeVisible()
  })
})
