import { expect, expectAccessible, expectNoHorizontalScroll, test } from './fixtures'

test('one strategy read over a group: who it is in now, what failed, the chart and a notification', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/strategies/lab-sol-ema')
  await page.getByRole('button', { name: 'US stocks' }).click()
  await page.getByRole('button', { name: 'Scan', exact: true }).click()
  await expect(page.getByRole('progressbar', { name: 'Markets read' })).toBeVisible()
  await expect(page.getByText(/^Of \d+ markets, the rules are long on \d+/)).toBeVisible({ timeout: 15_000 })
  await expect(page.getByText(/^The best of \d+ markets always looks good/)).toBeVisible()
  await expect(page.getByText(/^One stands out beyond that/)).toBeVisible()
  await expect(page.getByText(/better than \d+% of random dates/).first()).toBeVisible()
  await expect(page.getByText('Not read:')).toBeVisible()

  const now = page.getByRole('list', { name: 'Long or short now' })
  await expect(now.getByRole('listitem').first()).toBeVisible()
  const bell = now.getByRole('button', { name: /^Notify me when/ }).first()
  const box = (await bell.boundingBox())!
  expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(44) // a finger
  await bell.click()
  await expect(bell).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByText('You hear about these rules on')).toBeVisible()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)

  await page.reload() // the last scan and what is followed are kept
  await expect(page.getByText(/^Of \d+ markets, the rules are long on \d+/)).toBeVisible()
  await page.getByRole('button', { name: /^Stop following/ }).click()
  await expect(page.getByText('You hear about these rules on')).toHaveCount(0)
  await now.getByRole('link').first().click()
  await expect(page).toHaveURL(/\/trade\//)
})
