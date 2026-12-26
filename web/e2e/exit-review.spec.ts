import { API_URL } from './mock-api'
import { expect, expectAccessible, expectNoHorizontalScroll, httpError, test, type Page } from './fixtures'
import { JOURNAL_NOW } from '../src/test/journal'

const TRADE = 'p_33333333-0000-4000-8000-000000000001'
const shots = process.env.EXIT_SHOTS // a directory for the review screenshots, when set
const shot = async (page: Page, name: string) => {
  if (!shots) return
  const size = page.viewportSize()!
  const height = await page.evaluate(() => document.getElementById('main')!.scrollHeight + 130)
  await page.setViewportSize({ width: size.width, height: Math.min(Math.max(height, size.height), 6000) })
  await page.waitForTimeout(400)
  await page.screenshot({ path: `${shots}/${name}-${size.width}.png` })
  await page.setViewportSize(size)
}
const seed = async (page: Page, data: { trades?: number; inWindow?: boolean } = {}) =>
  expect((await page.request.post(`${API_URL}/__e2e/exit-fixture`, { data })).ok()).toBe(true)

test.beforeEach(async ({ page, isMobile }) => {
  await page.clock.install({ time: new Date(JOURNAL_NOW) })
  await page.setViewportSize(isMobile ? { width: 375, height: 812 } : { width: 1440, height: 900 })
})

for (const scheme of ['light', 'dark'] as const) {
  test(`a liquidated trade says whether it was the leverage, and the habits add them up (${scheme})`, { tag: '@mobile' }, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await seed(page)
    await page.goto(`/journal/trades/${TRADE}`)
    await expect(page.getByRole('heading', { name: 'Was it the stock or the leverage?' })).toBeVisible()
    await expect(page.getByText('The leverage took you out')).toBeVisible()
    const days = page.getByRole('region', { name: 'The price after your exit' })
    await expect(days.getByRole('listitem').filter({ hasText: '20 trading days later' })).toContainText('$864.00 more had it lasted')
    const kept = page.getByRole('region', { name: 'If you had kept the position' })
    await expect(kept.getByRole('listitem').filter({ hasText: 'At 10x' })).toContainText('Would have been liquidated on Nov 12, 2026')
    await expect(kept.getByRole('listitem').filter({ hasText: 'At 20x, as you had it' })).toContainText('Liquidated on Nov 9, 2026')
    await page.getByText('What this rests on').click()
    await expect(page.getByText(/from hourly bars/)).toBeVisible()
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)
    await shot(page, `trade-${scheme}`)

    await page.goto('/journal?tab=patterns')
    const verdicts = page.getByRole('list', { name: 'Verdicts' })
    await expect(verdicts.getByText('The leverage was the problem')).toBeVisible()
    await expect(page.getByRole('region', { name: 'By leverage' }).getByText(/Too few to judge/)).toBeVisible()
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)
    await shot(page, `summary-${scheme}`)
  })
}

test('days still to come are not guessed, and a few trades are not summed up', { tag: '@mobile' }, async ({ page }) => {
  await seed(page, { trades: 30, inWindow: true })
  await page.goto(`/journal/trades/${TRADE}`)
  await expect(page.getByText('Too soon to say')).toBeVisible()
  await expect(page.getByRole('region', { name: 'The price after your exit' }).getByText('Not yet')).toHaveCount(2)
  await expect(page.getByRole('heading', { name: 'If you had kept it until now' })).toBeVisible()
  await shot(page, 'trade-in-window')
  await page.goto('/journal?tab=patterns')
  await expect(page.getByText('Too early to tell.')).toBeVisible()
  await expect(page.getByRole('list', { name: 'Verdicts' })).toHaveCount(0)
  await expectNoHorizontalScroll(page)
  await shot(page, 'summary-early')
})

test.describe('a failure', () => {
  test.use({ allowedErrors: [httpError(500)] })
  test('a review that fails to load can be asked for again', async ({ page }) => {
    await seed(page)
    await page.route('**/api/journal/trades/*/exit', (r) => r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The prices could not be read.' } } }), { times: 1 })
    await page.goto(`/journal/trades/${TRADE}`)
    await expect(page.getByText('The prices could not be read.')).toBeVisible()
    await page.getByRole('button', { name: 'Try again' }).click()
    await expect(page.getByText('The leverage took you out')).toBeVisible()
  })
})
