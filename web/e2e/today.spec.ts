import { API_URL, DEMO } from './mock-api'
import { expect, expectAccessible, expectNoHorizontalScroll, httpError, test, type Page } from './fixtures'

const day = async (page: Page, scenario: 'quiet' | 'partial') =>
  expect((await page.request.post(`${API_URL}/__e2e/today-fixture`, { data: { scenario } })).ok()).toBe(true)

test('a busy day: the worst first, one tap from doing something about it', { tag: '@mobile' }, async ({ page, isMobile }) => {
  await page.goto('/today')
  await expect(page).toHaveTitle('Today · Foretrade')
  const rows = page.getByRole('region', { name: 'Now' }).getByRole('listitem')
  await expect(rows.first()).toContainText('SMSN long 20×: a 4.5% fall liquidates it.')
  await expect(rows.first()).toBeInViewport({ ratio: 1 }) // without scrolling
  await expect(rows.first().getByText('Real', { exact: true })).toBeVisible()
  await expect(page.getByRole('banner')).not.toContainText('PAPER') // the page is about both kinds of money
  for (const name of ['Last 24 hours', 'Coming up', 'Ideas']) await expect(page.getByRole('region', { name })).toBeVisible()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  if (process.env.TODAY_SHOTS) await page.screenshot({ path: `${process.env.TODAY_SHOTS}/today-${page.viewportSize()!.width}.png` })

  await expect(rows.nth(2)).toContainText('Your real account breaks 2 of your rules.')
  await expect(rows.nth(2).getByText('Real', { exact: true })).toBeVisible()
  await expect(rows.nth(4)).toContainText('NVDA fell below $175.00')
  const words = { position: { x: 120, y: 20 } } // the whole row is the link
  await (isMobile ? rows.nth(4).tap(words) : rows.nth(4).click(words))
  await expect(page).toHaveURL(/\/trade\/NVDA$/)
  await page.goBack()
  await page.getByRole('link', { name: 'All notifications' }).click()
  await expect(page.locator('#notifications')).toBeVisible()
})

test('a quiet day takes one line', { tag: '@mobile' }, async ({ page }) => {
  await day(page, 'quiet')
  await page.goto('/today')
  await expect(page.getByText('Nothing needs you right now.')).toBeVisible()
  await expect(page.getByRole('region', { name: 'Coming up' })).toBeVisible()
  await expect(page.getByRole('region')).toHaveCount(2)
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  await page.getByRole('link', { name: 'Add real trades' }).click()
  await expect(page).toHaveURL(/\/live$/)
})

test('a source that cannot be read is named, and the day is not called quiet', async ({ page }) => {
  await day(page, 'partial')
  await page.goto('/today')
  await expect(page.getByText(/Could not read your real positions just now, so this is not complete/)).toBeVisible()
  await expect(page.getByText('Nothing needs you right now.')).toHaveCount(0)
})

test('talking it through asks the agent about the lines on the page', async ({ page }) => {
  await page.goto('/today')
  await page.getByRole('button', { name: 'Talk it through' }).click()
  await expect(page).toHaveURL(/\/(chat\/|$)/)
  await expect(page.getByText(/My Today page says:/).first()).toBeVisible()
})

test('the star on a market puts it on Today, where it is arranged', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/trade/NVDA')
  const main = page.getByRole('main')
  await main.getByRole('button', { name: 'Watch NVDA' }).first().click()
  await expect(main.getByRole('button', { name: 'Watching NVDA. Change or stop' }).first()).toBeVisible()
  await page.goto('/trade/BTC')
  await main.getByRole('button', { name: 'Watch BTC' }).first().click()
  await main.getByRole('button', { name: 'Watching BTC. Change or stop' }).first().click()
  const dialog = page.getByRole('dialog', { name: 'Watching BTC' })
  await dialog.getByLabel(/^Target price/).fill('90,000')
  await dialog.getByLabel(/^Note/).fill('Only after the Fed')
  await expectAccessible(page, { main: false })
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toBeHidden()

  await page.goto('/today')
  const card = page.getByRole('region', { name: 'Watching' })
  await expect(card.getByRole('listitem')).toHaveCount(2)
  await expect(card.getByRole('listitem').nth(1)).toContainText('Target $90,000.00, 7.5% below the price')
  await expect(card.getByRole('listitem').nth(1)).toContainText('Only after the Fed')
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  await card.getByRole('button', { name: 'Arrange' }).click()
  await card.getByRole('button', { name: 'Move BTC up' }).click()
  await expect(card.getByRole('button', { name: 'Move NVDA down' })).toBeDisabled()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  await page.reload()
  await expect(card.getByRole('listitem').first()).toContainText('BTC')
})

test.describe('signing in', () => {
  test.use({ signedIn: false, allowedErrors: [httpError(401)] })
  test('leads to Today', { tag: '@mobile' }, async ({ page }) => {
    await page.goto('/')
    await page.getByLabel('Email').fill(DEMO.email)
    await page.getByLabel('Password', { exact: true }).fill(DEMO.password)
    await page.getByRole('button', { name: 'Sign in' }).click()
    await expect(page).toHaveURL('/today')
  })
})
