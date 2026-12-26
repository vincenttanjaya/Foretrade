import { API_URL } from './mock-api'
import { expect, expectAccessible, expectNoHorizontalScroll, test, type Page } from './fixtures'

const cost = (page: Page) => page.getByRole('region', { name: 'Cost on the real order book' })

test('the board sorts, filters and opens a perp', { tag: '@mobile' }, async ({ page, isMobile }) => {
  await page.goto('/board')
  await expect(page.getByRole('heading', { level: 1, name: 'Stock perps' })).toBeVisible()
  await expect(page.getByText('Binance\'s stock perps are turned off on this server.')).toBeVisible()
  await expectNoHorizontalScroll(page)
  await expectAccessible(page)
  // The shell clips what is too wide, so the rows' own right edges are measured.
  const edge = await page.locator('main :is(table, li)').filter({ visible: true }).evaluateAll((all) => Math.max(...all.map((e) => e.getBoundingClientRect().right)))
  expect(edge).toBeLessThanOrEqual(page.viewportSize()!.width - 15)

  if (isMobile) await page.getByRole('combobox', { name: 'Sort by' }).selectOption('room')
  else await page.getByRole('button', { name: /^Liquidation at max/ }).click()
  await expect(page).toHaveURL(/sort=room/)
  await page.getByRole('group', { name: 'Region' }).getByRole('button', { name: 'Asia' }).click()
  await page.getByRole('searchbox', { name: 'Search perps' }).fill('japan')
  const japan = page.getByRole('link', { name: 'JP225' }).filter({ visible: true })
  await expect(japan).toHaveCount(1)
  if (isMobile) {
    await page.getByText('Why some are unknown').filter({ visible: true }).first().tap()
    await expect(page.getByText('There is no stock price to compare it with here.').filter({ visible: true }).first()).toBeVisible()
  }
  await expectNoHorizontalScroll(page)
  await japan.click()
  await expect(page).toHaveURL(/\/trade\/JP225$/)
  await page.goBack()
  await expect(page.getByRole('searchbox', { name: 'Search perps' })).toHaveValue('japan') // the choice survives
})

test('the ticket prices the order on the real book, beside the paper fill', { tag: '@mobile' }, async ({ page }) => {
  expect((await page.request.post(`${API_URL}/api/portfolio/reset`, { data: { mode: 'perp' } })).ok()).toBe(true)
  await page.goto('/trade/NVDA?side=buy')
  const size = page.getByLabel('Order size (USD)')
  await size.fill('30000')
  await expect(cost(page).getByText(/^In and straight out again: \$/)).toBeVisible()
  await expect(cost(page).getByText('To break even')).toBeVisible()
  await expect(cost(page).getByText(/Your paper order fills by its own simple model/)).toBeVisible()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  await size.fill('3000000') // the mock's book holds $2M a side
  await expect(cost(page).getByText(/^Too big to price: the best prices we can read hold \$2,000,000 of it/)).toBeVisible()
  await expect(cost(page).getByText('Unknown')).toHaveCount(5)
  await page.getByRole('button', { name: 'Limit' }).click() // a resting order doesn't walk the book
  await expect(cost(page)).toHaveCount(0)
})
