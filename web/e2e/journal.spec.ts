import { API_URL } from './mock-api'
import { expect, expectAccessible, expectNoHorizontalScroll, httpError, test, type Page } from './fixtures'
import { JOURNAL_NOW } from '../src/test/journal'

const shots = process.env.JOURNAL_SHOTS // a directory for the review screenshots, when set
const shot = async (page: Page, name: string) => {
  if (!shots) return
  // The shell scrolls inside <main>: grow the window to it, so one picture holds the whole page.
  const size = page.viewportSize()!
  const height = await page.evaluate(() => document.getElementById('main')!.scrollHeight + 130)
  await page.setViewportSize({ width: size.width, height: Math.min(Math.max(height, size.height), 5000) })
  await page.waitForTimeout(400)
  await page.screenshot({ path: `${shots}/${name}-${size.width}.png` })
  await page.setViewportSize(size)
}
const seed = async (page: Page, scenario: 'many' | 'few' | 'real' | 'ask') =>
  expect((await page.request.post(`${API_URL}/__e2e/journal-fixture`, { data: { scenario } })).ok()).toBe(true)

test.beforeEach(async ({ page, isMobile }) => {
  await page.clock.install({ time: new Date(JOURNAL_NOW) })
  if (isMobile) await page.setViewportSize({ width: 375, height: 812 })
})

test('an empty journal says how it fills', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/journal')
  await expect(page.getByRole('heading', { name: 'No trades yet' })).toBeVisible()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
})

for (const scheme of ['light', 'dark'] as const) {
  test(`trades, a day of them, and one trade's page (${scheme})`, { tag: '@mobile' }, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await seed(page, 'many')
    await page.goto('/journal')
    await expect(page.getByRole('heading', { level: 1, name: 'Journal' })).toBeVisible()
    await expect(page.getByRole('main').getByText('Paper', { exact: true }).first()).toBeVisible()
    await expect(page.getByText('34 closed trades')).toBeVisible()
    await expect(page.getByText('Too early to judge.')).toHaveCount(0)
    await expect(page.getByRole('heading', { name: 'December 2026' })).toBeVisible()
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)
    await shot(page, `trades-${scheme}`)

    const day = page.getByRole('button', { name: /^Thursday, December 17: (made|lost) \$[\d,.]+ in 1 trade$/ })
    await day.click()
    await expect(day).toHaveAttribute('aria-pressed', 'true')
    await expect(page.getByRole('heading', { name: 'Thursday, December 17' })).toBeVisible()
    const row = page.getByRole('listitem').filter({ hasText: 'Dec 17, 2026' })
    await expect(row).toHaveCount(1)
    await row.getByRole('link').click()

    await expect(page).toHaveURL(/\/journal\/trades\/p_/)
    await expect(page.getByRole('img', { name: /price while the trade was open/ })).toBeVisible()
    await expect(page.getByText('How far the price went against you and for you')).toBeVisible()
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)
    await shot(page, `trade-${scheme}`)
  })

  test(`habits, the breakdown and a written week (${scheme})`, { tag: '@mobile' }, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await seed(page, 'many')
    await page.goto('/journal?tab=patterns')
    await expect(page.getByRole('heading', { name: 'You hold losers longer than winners' })).toBeVisible()
    await expect(page.getByText('Costing you')).toBeVisible()
    await page.getByLabel('Break down by').selectOption('side')
    await expect(page.getByRole('main').locator('div').getByText('Long', { exact: true }).and(page.locator(':not(option)'))).toBeVisible()
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)
    await shot(page, `patterns-${scheme}`)

    await page.getByRole('button', { name: 'Reviews' }).click()
    await expect(page.getByRole('heading', { name: /Dec 14 to Dec 20/ })).toBeVisible()
    await expect(page.getByText('Too early to judge.')).toBeVisible() // a week is a small sample even in a long record
    await page.getByRole('button', { name: /Write my review · 2 credits/ }).click()
    await expect(page.getByText('Reading your week.')).toBeVisible()
    await page.clock.runFor(10_000)
    await expect(page.getByRole('heading', { name: 'Change this next week' })).toBeVisible()
    await expectNoHorizontalScroll(page)
    await shot(page, `review-${scheme}`)
    await page.getByRole('button', { name: 'Week before' }).click()
    await expect(page.getByRole('heading', { name: /Dec 7 to Dec 13/ })).toBeVisible()
  })

  test(`the question after a close takes three taps (${scheme})`, { tag: '@mobile' }, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await seed(page, 'ask')
    await page.goto('/account')
    const card = page.getByRole('complementary', { name: 'Note on the trade you just closed' })
    await expect(card).toBeVisible()
    for (const b of await card.getByRole('button').all()) expect((await b.boundingBox())!.height).toBeGreaterThanOrEqual(page.viewportSize()!.width < 768 ? 43.9 : 35.9)
    if (shots) await page.screenshot({ path: `${shots}/prompt-${scheme}-${page.viewportSize()!.width}.png` })
    await card.getByRole('button', { name: 'Breakout' }).click()
    await expect(card.getByText('How did you feel?')).toBeFocused()
    await expectAccessible(page)
    await card.getByRole('button', { name: 'Calm' }).click()
    await card.getByRole('button', { name: 'Good decision' }).click()
    await expect(card.getByText('Saved in your journal.')).toBeVisible()
    await page.clock.runFor(2_500)
    await expect(card).toHaveCount(0)
    await page.reload()
    await expect(page.getByRole('heading', { level: 1, name: 'Paper account' })).toBeVisible()
    await expect(card).toHaveCount(0)
  })
}

test('notes are saved as they are written and come back', { tag: '@mobile' }, async ({ page }) => {
  await seed(page, 'few')
  await page.goto('/journal')
  await expect(page.getByText('Too early to judge.')).toBeVisible()
  await page.getByRole('link', { name: /ETH long.*Open/ }).click()
  await expect(page.getByRole('heading', { name: 'Your notes, while it is open' })).toBeVisible()
  await page.getByRole('button', { name: 'Range bounce' }).click()
  await page.getByLabel('Stop price').fill('3,900')
  await page.getByLabel('What would prove you wrong').fill('A close below the last low')
  await page.getByLabel('Notes').fill('Waited for the retest.')
  await page.getByLabel('Notes').blur()
  await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible()
  await page.reload()
  await expect(page.getByRole('button', { name: 'Range bounce' })).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByLabel('Stop price')).toHaveValue('3900')
  await expect(page.getByLabel('Notes')).toHaveValue('Waited for the retest.')
})

test("the question leaves the trade page's own bar free", { tag: '@mobile' }, async ({ page, isMobile }) => {
  await seed(page, 'ask')
  await page.goto('/trade/ETH')
  const card = page.getByRole('complementary', { name: 'Note on the trade you just closed' })
  await expect(card).toBeVisible()
  await expectNoHorizontalScroll(page)
  if (shots) await page.screenshot({ path: `${shots}/prompt-trade-${page.viewportSize()!.width}.png` })
  if (isMobile) await page.getByRole('navigation', { name: 'Trade actions' }).getByRole('button', { name: 'Trade' }).click({ trial: true, timeout: 5_000 }) // fails when something covers it
  await card.getByRole('button', { name: 'Not now' }).click()
  await expect(card).toHaveCount(0)
})

test('real trades stand apart from paper ones', { tag: '@mobile' }, async ({ page }) => {
  await seed(page, 'real')
  await page.goto('/journal')
  await expect(page.getByText('34 closed trades')).toBeVisible()
  await page.getByRole('button', { name: 'Real accounts' }).click()
  await expect(page.getByText('Real money').first()).toBeVisible()
  await expect(page.getByText('1 closed trade', { exact: true })).toBeVisible() // none of the 34 paper ones
  await expect(page.getByText('Main (Binance)')).toBeVisible()
  await expect(page.getByText(/^1 trade is over, but some of its fills are missing/)).toBeVisible()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  await shot(page, 'real')
  await page.getByRole('link', { name: /ETH long/ }).click()
  await expect(page.getByText('Real money · Main')).toBeVisible()
  await expect(page.getByText('Not recorded').first()).toBeVisible()
  await expectNoHorizontalScroll(page)
  await shot(page, 'real-trade')
  await page.getByRole('main').getByRole('link', { name: 'Journal', exact: true }).click()
  await page.getByRole('link', { name: /SOL long.*Fills missing/ }).click()
  await expect(page.getByText('Result not known')).toBeVisible()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  await shot(page, 'real-partial')
})

test('a real journal without an account says how to add one', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/journal?account=real')
  await expect(page.getByRole('link', { name: 'Add a real account' })).toHaveAttribute('href', '/live')
  await expectAccessible(page)
  await shot(page, 'real-empty')
})

test.describe('when the journal cannot be read', () => {
  test.use({ allowedErrors: [httpError(500)] })
  test('it says so and offers to try again', async ({ page }) => {
    let down = true
    await page.route('**/api/journal/stats*', (route) => (down ? route.fulfill({ status: 500, headers: { 'Access-Control-Allow-Origin': 'http://localhost:4180', 'Access-Control-Allow-Credentials': 'true' }, json: { error: { code: 'internal', message: 'Something went wrong.' } } }) : route.continue()))
    await seed(page, 'few')
    await page.goto('/journal')
    await expect(page.getByRole('main').getByRole('alert')).toBeVisible()
    down = false
    await page.getByRole('button', { name: 'Try again' }).click()
    await expect(page.getByText('8 closed trades', { exact: true })).toBeVisible()
  })
})
