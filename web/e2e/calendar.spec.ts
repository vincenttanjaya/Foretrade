import { expect, expectAccessible, expectNoHorizontalScroll, httpError, test } from './fixtures'
import type { Page } from './fixtures'
import { API_URL } from './mock-api'

// The recorded calendar starts on Monday 4 January 2027; the reader is in Jakarta, where New York's day ends at 4 AM.
test.use({ timezoneId: 'Asia/Jakarta' })
test.beforeEach(({ page }) => page.clock.setFixedTime(new Date('2027-01-08T02:00:00Z')))

const shots = process.env.CALENDAR_SHOTS // a directory for the review screenshots, when set
const shot = async (page: Page, name: string) => {
  if (!shots) return
  // The shell scrolls <main>, not the page: grow the window to its content for one full picture.
  const size = page.viewportSize()!
  const height = await page.locator('#main').evaluate((el) => el.scrollHeight)
  await page.setViewportSize({ width: size.width, height: Math.max(size.height, height + 80) })
  await page.waitForTimeout(400)
  await page.screenshot({ path: `${shots}/${name}-${size.width}.png` })
  await page.setViewportSize(size)
}
async function touchable(page: Page) {
  for (const b of await page.getByRole('main').getByRole('button').all())
    if (await b.isVisible()) expect((await b.boundingBox())!.height, await b.innerText()).toBeGreaterThanOrEqual(44)
}

for (const scheme of ['light', 'dark'] as const) {
  test(`two weeks ahead, in the reader's own time (${scheme})`, { tag: '@mobile' }, async ({ page, isMobile }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await page.goto('/calendar')
    await expect(page.getByRole('heading', { level: 1, name: 'Calendar' })).toBeVisible()
    await expect(page.getByRole('heading', { name: 'Jan 4 to Jan 17' })).toBeVisible()
    await expect(page.getByRole('region', { name: 'Report dates not known' })).toContainText('MSFT')

    // Nvidia reports on Tuesday after New York's close: Wednesday 4 AM here.
    const nvidia = page.getByRole('button', { name: /Nvidia reports results/ }).filter({ visible: true })
    await expect(nvidia).toContainText('after 4:00 AM')
    if (isMobile) await expect(page.getByRole('region', { name: 'Wed, Jan 13' })).toContainText('Nvidia reports results')
    await expect(page.getByText('US jobs report for December').filter({ visible: true })).toBeVisible()
    await nvidia.click()
    await expect(page.getByText('Your paper long is liquidated 6.1% away. A usual report moves it further than that.')).toBeVisible()
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)
    if (isMobile) await touchable(page)
    await shot(page, `calendar-${scheme}`)
  })
}

test('filters and weeks are in the address', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/calendar')
  await page.getByRole('button', { name: 'Holidays' }).click()
  await expect(page.getByText(/Closed: Tokyo/).filter({ visible: true })).toBeVisible()
  await expect(page.getByText(/Nvidia reports/).filter({ visible: true })).toHaveCount(0)
  await page.getByRole('button', { name: 'Macro' }).click()
  await page.getByRole('button', { name: 'Two weeks later' }).click()
  await expect(page.getByText('Fed rate decision').filter({ visible: true })).toBeVisible()
  await expect(page).toHaveURL(/show=macro/)
  await expect(page).toHaveURL(/from=2027-01-18/)
  await page.reload()
  await expect(page.getByText('Fed rate decision').filter({ visible: true })).toBeVisible()
  await page.getByRole('button', { name: 'Today' }).click()
  await expect(page.getByRole('heading', { name: 'Jan 4 to Jan 17' })).toBeVisible()
})

test('a date the reader looked up, and reminders', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/calendar')
  await page.getByRole('button', { name: /MSFT/ }).click()
  const dialog = page.getByRole('dialog', { name: 'When does Microsoft report?' })
  await dialog.getByLabel('Day, where it is listed').fill('2027-01-14')
  await dialog.getByLabel('Time').selectOption('after')
  await dialog.getByRole('button', { name: 'Save date' }).click()
  await expect(dialog).toBeHidden()
  const row = page.getByRole('button', { name: /Microsoft reports results/ }).filter({ visible: true })
  await expect(row).toContainText('after 4:00 AM')
  await expect(page.getByRole('region', { name: 'Report dates not known' })).toHaveCount(0)

  await page.getByRole('checkbox', { name: /Remind me the day before/ }).check()
  await expect(page.getByRole('checkbox', { name: /Remind me the day before/ })).toBeEnabled()
  await page.reload()
  await expect(page.getByRole('checkbox', { name: /Remind me the day before/ })).toBeChecked()

  await row.click()
  await page.getByRole('button', { name: 'Change the date' }).click()
  await page.getByRole('button', { name: 'Remove my date' }).click()
  await expect(page.getByRole('region', { name: 'Report dates not known' })).toContainText('MSFT')
})

test('the trade page warns of a report within a week', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/trade/NVDA')
  const notice = page.getByRole('link', { name: /Nvidia reports results/ })
  await expect(notice).toContainText('in 5 days, after 4:00 AM. Usual move 7.1%; your liquidation is 6.1% away.')
  await expectNoHorizontalScroll(page)
  await shot(page, 'trade')
  await notice.click()
  await expect(page.getByRole('heading', { level: 1, name: 'Calendar' })).toBeVisible()
})

test.describe('when it fails', () => {
  test.use({ allowedErrors: [httpError(500)] })
  test('it says so and loads on a second try', async ({ page }) => {
    await page.route(`${API_URL}/api/calendar?*`, (route) => route.fulfill({ status: 500, contentType: 'application/json', body: '{"error":{"code":"internal","message":"Something broke."}}' }), { times: 1 })
    await page.goto('/calendar')
    await expect(page.getByText("The calendar didn't load.")).toBeVisible()
    await page.getByRole('button', { name: 'Retry' }).click()
    await expect(page.getByText(/Nvidia reports results/).filter({ visible: true })).toBeVisible()
  })
})
