import { expect, expectAccessible, expectNoHorizontalScroll, test } from './fixtures'

test('a backtest says whether it could be luck, in words, then the parts and the nearby settings', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/strategies/lab-sol-ema')
  await expect(page.getByRole('heading', { name: 'Could this be luck?' })).toBeVisible()
  await expect(page.getByText('This result could be luck.')).toBeVisible()
  await expect(page.getByText(/^It did better than 71% of the same trades taken at random dates/)).toBeVisible()
  await expect(page.getByRole('table', { name: /earlier and the later part/ })).toBeVisible()
  const grid = page.getByRole('table', { name: 'The return with nearby settings' })
  await expect(grid.getByRole('row')).toHaveCount(6)
  const box = (await grid.boundingBox())!
  expect(box.x + box.width).toBeLessThanOrEqual(page.viewportSize()!.width) // the whole grid on a phone
  await page.getByText('How this was checked').click()
  await expect(page.getByText(/^Random entries: 1000 runs/)).toBeVisible()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
})

test('a leveraged run is checked under its own rules', async ({ page }) => {
  await page.goto('/strategies/lab-sol-ema')
  await page.getByRole('button', { name: 'Test at 10×' }).click()
  const asked = page.waitForRequest((r) => r.url().endsWith('/api/strategies/check') && r.postDataJSON().perp?.leverage === 10)
  await page.locator('summary', { hasText: 'Could this be luck?' }).click()
  await asked
  await expect(page.getByText('This result could be luck.')).toHaveCount(2)
})

test.describe('a busy server', () => {
  test.use({ allowedErrors: [/503/] })

  test('a check that fails can be asked again', async ({ page }) => {
    let failed = false
    await page.route('**/api/strategies/check', async (route) => {
      if (failed) return route.continue()
      failed = true
      await route.fulfill({ status: 503, json: { error: { code: 'unavailable', message: 'The server is busy with other checks. Try again in a minute.' } } })
    })
    await page.goto('/strategies/lab-sol-ema')
    await expect(page.getByText('The server is busy with other checks. Try again in a minute.')).toBeVisible()
    await page.getByRole('button', { name: 'Try again' }).click()
    await expect(page.getByText('This result could be luck.')).toBeVisible()
  })
})
