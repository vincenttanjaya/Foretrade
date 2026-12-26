import { expect, expectAccessible, expectNoHorizontalScroll, httpError, test, type Page } from './fixtures'
import { API_URL } from './mock-api'
import { changed } from './mock-exchanges'

const shots = process.env.EXCHANGES_SHOTS // a directory for the review screenshots, when set
const shot = async (page: Page, name: string) => {
  if (shots) await page.screenshot({ path: `${shots}/${name}-${page.viewportSize()!.width}.png` })
}

test('what the exchanges changed, and how old the terms are', { tag: '@mobile' }, async ({ page }) => {
  await page.route('**/api/market/terms-changes', (r) => r.fulfill({ json: changed }))
  await page.goto('/calendar#exchanges') // as a notice links to it
  const section = page.getByRole('region', { name: 'What changed on the exchanges' })
  await expect(section.getByRole('heading')).toBeInViewport()
  await expect(section).toContainText('PopDEX could not be read since')
  const nvda = section.getByRole('listitem').filter({ hasText: 'NVDA' }).first()
  await expect(nvda).toContainText('Maximum leverage 20× → 10×')
  await expect(nvda).toContainText('Stricter')
  await expect(nvda).toContainText('Yours')
  await expect(nvda).toContainText('Between Jan 5, 2027 and Jan 6, 2027')
  await expect(section.getByText('Highest funding')).toHaveCount(0)
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  await shot(page, 'calendar')
  await section.getByRole('button', { name: 'Show all 7' }).click()
  await expect(section.getByText('Highest funding')).toBeVisible()
  await nvda.getByRole('link', { name: 'NVDA' }).click()
  await expect(page).toHaveURL(/\/trade\/NVDA$/)
})

test.describe('without an answer', () => {
  test.use({ allowedErrors: [httpError(500)] })
  test('nothing changed, and a list that did not load', async ({ page }) => {
    await page.goto('/calendar')
    const section = page.getByRole('region', { name: 'What changed on the exchanges' })
    await expect(section).toContainText('No change seen yet.')
    await expect(section).toContainText('Margin terms last read on Dec 24, 2026.')
    await section.scrollIntoViewIfNeeded()
    await shot(page, 'calendar-quiet')
    await page.route('**/api/market/terms-changes', (r) => r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'Something broke.' } } }))
    await page.reload()
    await expect(section.getByRole('alert')).toBeVisible()
    await page.unroute('**/api/market/terms-changes')
    await section.getByRole('button', { name: 'Retry' }).click()
    await expect(section).toContainText('No change seen yet.')
  })
})

test('the ticket says of which day its margin terms are, and that the exchange stopped the contract', { tag: '@mobile' }, async ({ page }) => {
  expect((await page.request.post(`${API_URL}/api/portfolio/reset`, { data: { mode: 'perp' } })).ok()).toBe(true)
  await page.route('**/api/portfolio/perp-rules', async (r) => {
    const res = await r.fetch()
    const rules = await res.json()
    Object.assign(rules.symbols.NVDA, { asOf: '2027-01-06', since: '2026-12-24', status: 'halted' })
    await r.fulfill({ response: res, json: rules })
  })
  await page.goto('/trade/NVDA')
  await page.getByRole('button', { name: 'Manual', exact: true }).click()
  await expect(page.getByText('up to 20× · PopDEX terms of Jan 6, 2027')).toBeVisible()
  await expect(page.getByRole('note').filter({ hasText: 'PopDEX takes no orders in NVDAUSDT for now.' })).toBeVisible()
  await expect(page.getByText(/last seen there on Jan 6, 2027 and the same since Dec 24, 2026 at least/)).toBeVisible()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  await page.getByRole('slider', { name: 'Leverage' }).scrollIntoViewIfNeeded()
  await shot(page, 'ticket')
  await page.getByRole('link', { name: 'What changed lately' }).click()
  await expect(page.getByRole('region', { name: 'What changed on the exchanges' })).toBeVisible()
  await page.goto('/account')
  await expect(page.getByText(/Its margin terms here are of Dec 24, 2026\./)).toBeVisible()
  await page.getByText(/Its margin terms here are of/).scrollIntoViewIfNeeded()
  await shot(page, 'account')
})
