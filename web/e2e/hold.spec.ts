import { API_URL } from './mock-api'
import { expect, expectAccessible, expectNoHorizontalScroll, httpError, test, type Page } from './fixtures'

const ways = (page: Page) => page.getByRole('region', { name: 'Ways to put it on' })

test('the planner answers first, follows the sliders and keeps the inputs in the link', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/hold')
  await expect(page.getByRole('heading', { name: 'Which stock do you want to hold?' })).toBeVisible()
  await page.getByRole('textbox', { name: 'Stock' }).or(page.getByRole('combobox', { name: 'Stock' })).fill('nvda')
  await page.getByRole('button', { name: 'Check' }).click()

  await expect(page.getByText(/^At 20× isolated, 93% of past 60-day holds of NVDA that started 40% or more below its 52-week high were liquidated\.$/)).toBeVisible()
  await expect(page.getByText(/^With \$[\d,]+ more behind it \(effective [\d.]+×\): \d+%\.$/)).toBeVisible()
  await expect(page.getByText(/^Of the liquidated ones, \d+% would have ended in profit had they survived\.$/)).toBeVisible()
  await expect(page.getByRole('img', { name: /^Past 60-day holds liquidated/ })).toBeVisible()
  await expect(page.getByText(/Past frequency is not a forecast/)).toHaveCount(1)

  const leverage = page.getByRole('slider', { name: 'Leverage setting' })
  await leverage.focus()
  for (let i = 0; i < 16; i++) await page.keyboard.press('ArrowLeft')
  await expect(page.getByText(/^At 4× isolated, \d+% of past/)).toBeVisible()
  await page.getByRole('slider', { name: 'How long you will hold' }).focus()
  await page.keyboard.press('ArrowRight')
  await expect(page).toHaveURL(/\/hold\?symbol=NVDA&days=90&lev=4$/)
  for (const slider of await page.getByRole('slider').all()) expect((await slider.boundingBox())!.height).toBeGreaterThanOrEqual(44)
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)

  await page.reload() // the link is the plan
  await expect(page.getByText(/^At 4× isolated, \d+% of past 90-day holds of NVDA/)).toBeVisible()
})

test('a price that proves you right prices every way to put it on, and a plan opens the paper ticket', { tag: '@mobile' }, async ({ page }) => {
  expect((await page.request.post(`${API_URL}/api/portfolio/reset`, { data: { mode: 'perp' } })).ok()).toBe(true)
  await page.goto('/hold?symbol=NVDA&money=5000&times=4')
  await expect(page.getByText(/^With \$4,000 more behind it \(effective 4×\)/)).toBeVisible()
  await expect(ways(page).getByRole('heading', { level: 3 })).toHaveText(['All of it at 20×', 'Your setup', /^Lower, /, 'In 4 steps', 'With a stop', 'No leverage'])
  await expect(ways(page).getByText('If it takes twice as long')).toHaveCount(0)
  await page.getByRole('button', { name: '+20%' }).click()
  await expect(ways(page).getByText('If it takes twice as long')).toHaveCount(6)
  await expect(page).toHaveURL(/target=/)

  await page.getByRole('link', { name: 'Use this plan on paper: Your setup' }).click()
  await expect(page.getByText(/^Pre-filled from your holding plan\. The stop is where the plan ends/)).toBeVisible()
  await expect(page.getByLabel('Order size (USD)')).toHaveValue('20000')
  await expect(page.getByRole('slider', { name: 'Leverage' })).toHaveValue('20')
  await expect(page.getByLabel('Stop loss')).not.toHaveValue('')
  await expect(page.getByLabel('Take profit')).not.toHaveValue('')
  await expect(page.getByText(/^At 20× isolated, 93% of past 60-day holds of NVDA/)).toBeVisible() // HoldCheck
  await expectNoHorizontalScroll(page)
  await page.getByRole('button', { name: 'Confirm buy (paper)' }).click()
  await expect(page.getByRole('status').filter({ hasText: /^Bought [\d,.]+ NVDA/ })).toBeVisible()
})

test('a later step becomes a limit order', async ({ page }) => {
  await page.goto('/hold?symbol=NVDA')
  await page.getByRole('link', { name: 'Paper limit order for step 2' }).click()
  await expect(page.getByRole('button', { name: /^Place limit buy · \$/ })).toBeVisible()
})

test('a stock with no market here has figures and no ticket', async ({ page }) => {
  await page.goto('/hold?symbol=ADBE')
  await expect(page.getByText(/^ADBE has no market in this app/)).toBeVisible()
  await expect(page.getByRole('link', { name: /^Use this plan on paper/ })).toHaveCount(0)
})

test.describe('what cannot be answered says why', () => {
  test.use({ allowedErrors: [httpError(400)] })
  test('an unknown ticker, a price on the wrong side, and a history too short', async ({ page }) => {
    await page.goto('/hold?symbol=NOPE')
    await expect(page.getByRole('alert')).toContainText('NOPE is not a ticker with a price history')
    await page.goto('/hold?symbol=NVDA&target=1')
    await expect(page.getByRole('alert')).toContainText('must be above today')
    await page.goto('/hold?symbol=NEWCO')
    await expect(page.getByText(/^NEWCO has 15 days of price history here, too few/)).toBeVisible()
    await expect(ways(page)).toHaveCount(0)
  })
})
