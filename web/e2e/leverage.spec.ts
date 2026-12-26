import { expect, expectAccessible, expectNoHorizontalScroll, test } from './fixtures'

test('the same rules at 20x say what liquidation did, and the optimizer follows', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/strategies/lab-sol-ema')
  await expect(page.getByRole('heading', { name: 'The same rules with leverage' })).toBeVisible()
  await page.getByRole('button', { name: '20×' }).click()
  await page.getByRole('button', { name: 'Test at 20×' }).click()

  await expect(page.getByText(/^At 20×, \d+ of \d+ trades were liquidated/)).toBeVisible()
  await expect(page.getByText(/^The same trades at 1× ended at .*, and buying SOL and holding it without leverage at /)).toBeVisible()
  const levels = page.getByRole('table', { name: /at each leverage/ })
  await expect(levels.getByRole('rowheader')).toHaveText(['1×', '3×', '5×', '10×', '20×'])
  for (const b of await page.getByRole('group', { name: 'Leverage' }).getByRole('button').all()) expect((await b.boundingBox())!.height).toBeGreaterThanOrEqual(44)
  await expectNoHorizontalScroll(page)

  await page.getByText('What this rests on').click()
  await expect(page.getByText(/^Funding: for 62% of the hours/)).toBeVisible()
  await page.getByText(/^The \d+ trades at 20×$/).click()
  await expect(page.getByRole('cell', { name: 'Liquidated', exact: true })).toBeVisible()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  await expect(page.getByText('Modified · not saved')).toHaveCount(0) // the plain backtest above is untouched
})

test('the optimizer searches under the leverage last tested', async ({ page }) => {
  await page.goto('/strategies/lab-sol-ema')
  await page.getByRole('button', { name: 'Optimize stops' }).click()
  await expect(page.getByRole('heading', { name: 'Sharpe by stop and target', exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Test at 10×' }).click()
  await expect(page.getByRole('heading', { name: 'Sharpe by stop and target at 10×' })).toBeVisible()
})

test('a setting out of range is named beside its field', async ({ page }) => {
  await page.goto('/strategies/lab-sol-ema')
  await page.getByText('Margin, fees and funding').click()
  await page.getByLabel('Fee per side %').fill('9')
  await expect(page.getByText('Enter 0 to 1.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Test at 10×' })).toBeDisabled()
})
