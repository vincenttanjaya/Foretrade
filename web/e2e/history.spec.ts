import { readFile } from 'node:fs/promises'
import { expect, expectNoHorizontalScroll, httpError, test, type Page } from './fixtures'
import { API_URL, WEB_URL } from './mock-api'

const seed = async (page: Page, data: { trades?: number; forecasts?: number }) =>
  expect((await page.request.post(`${API_URL}/__e2e/history-fixture`, { data })).ok()).toBe(true)
const trades = (page: Page) => page.locator('.card').filter({ has: page.getByRole('heading', { name: 'Every simulated fill' }) })

test('the trade history loads to its end and keeps every page through a new fill', { tag: '@mobile' }, async ({ page }) => {
  await seed(page, { trades: 150 })
  await page.goto('/account')
  const card = trades(page), rows = card.locator('tbody tr')
  await expect(card).toContainText('100 newest trades')
  await expect(rows).toHaveCount(100)
  await card.getByRole('button', { name: 'Load more' }).click()
  await expect(rows).toHaveCount(151)
  await expect(card).toContainText('All 151 trades')
  await expect(card.getByRole('button', { name: 'Load more' })).toHaveCount(0)
  await expect(rows.last()).toContainText('Swing 1')

  expect((await page.request.post(`${API_URL}/api/orders`, { data: { symbol: 'BTC', side: 'buy', notional: 100, note: 'After paging' } })).ok()).toBe(true)
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange'))) // the portfolio poll sees the new revision
  await expect(rows.first()).toContainText('After paging')
  await expect(rows).toHaveCount(152)
  await expectNoHorizontalScroll(page)
})

test('Export CSV downloads the whole history from the API origin', { tag: '@mobile' }, async ({ page }) => {
  await seed(page, { trades: 150 })
  expect((await page.request.post(`${API_URL}/api/orders`, { data: { symbol: 'BTC', side: 'buy', notional: 100, note: '=1+1, "x"' } })).ok()).toBe(true)
  await page.goto('/account')
  const download = page.waitForEvent('download')
  await trades(page).getByRole('button', { name: 'Export CSV' }).click()
  const file = await download
  expect(file.suggestedFilename()).toMatch(/^foretrade-trades-\d{4}-\d\d-\d\d\.csv$/)
  const lines = (await readFile(await file.path(), 'utf8')).split('\r\n')
  expect(lines).toHaveLength(154) // header, 152 fills (not only the 100 on screen), the last line's end
  expect(lines[0]).toMatch(/^createdAt,symbol,side,/)
  expect(lines[1]).toContain(`,manual,"'=1+1, ""x""",`)
})

test.describe('failures', () => {
  test.use({ allowedErrors: [httpError(500)] })

  test('a failed page and a failed export say so and can be tried again', async ({ page }) => {
    await seed(page, { trades: 150 })
    const down = (url: URL) => url.pathname === '/api/portfolio/trades.csv' || url.searchParams.has('before')
    await page.route(down, (route) => route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'Something went wrong.' } }, headers: { 'Access-Control-Allow-Origin': WEB_URL, 'Access-Control-Allow-Credentials': 'true' } }))
    await page.goto('/account')
    const card = trades(page)
    await card.getByRole('button', { name: 'Export CSV' }).click()
    await expect(page.getByRole('alert').filter({ hasText: 'Something went wrong.' })).toBeVisible()
    await page.getByRole('button', { name: 'Dismiss notification' }).click()
    await card.getByRole('button', { name: 'Load more' }).click()
    await expect(card.getByRole('alert')).toHaveText('Something went wrong.')
    await page.unroute(down)
    await card.getByRole('button', { name: 'Try again' }).click()
    await expect(card).toContainText('All 151 trades')
  })
})

test('older forecasts load under the list, and a search can reach them', { tag: '@mobile' }, async ({ page }) => {
  await seed(page, { forecasts: 230 })
  await page.goto('/forecasts')
  await expect(page.getByText('Foretrade · 200+ forecasts')).toBeVisible()
  await page.getByLabel('Search forecasts').fill('week 5 above')
  await expect(page.getByText('No forecasts match these filters.')).toBeVisible()
  await page.getByRole('button', { name: 'Load more' }).click()
  await expect(page.getByRole('link', { name: /Will SOL close week 5 above/ })).toBeVisible()
  await expect(page.getByText('Showing 1 of 231 forecasts')).toBeVisible()
  await expect(page.getByText('All 231 forecasts')).toBeVisible()
  await expectNoHorizontalScroll(page)
})
