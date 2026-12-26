import { API_URL } from './mock-api'
import { expect, expectAccessible, expectNoHorizontalScroll, httpError, test, type Page } from './fixtures'

const move = (page: Page, name: string) => page.getByRole('group', { name: 'Your move' }).getByRole('button', { name })
const bar = (page: Page, n: number) => expect(page.getByText(`Bar ${n} of `)).toBeVisible()

test('a round is played bar by bar, survives a reload and is scored at the end', { tag: '@mobile' }, async ({ page, isMobile }) => {
  await page.goto('/practice')
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Practice on past charts')
  await expect(page.getByRole('banner')).toContainText('PRACTICE')
  await expect(page.getByRole('banner')).not.toContainText('PAPER')
  await expectAccessible(page)
  await page.getByRole('group', { name: 'Bars to play' }).getByRole('button', { name: '30' }).click()
  await page.getByRole('button', { name: 'Start a round' }).click()

  await bar(page, 0)
  await expect(move(page, 'Close')).toBeDisabled()
  if (isMobile) {
    // The row is under the thumb without scrolling, and each button is a finger tall.
    const { height } = page.viewportSize()!
    for (const name of ['Next bar', 'Buy', 'Sell', 'Close']) {
      const box = (await move(page, name).boundingBox())!
      expect(box.height).toBeGreaterThanOrEqual(44)
      expect(box.y).toBeGreaterThan(height * 0.6)
      expect(box.y + box.height).toBeLessThan(height)
    }
  }
  await expect(page.getByText(/^Buy about \$[\d,.]+ with \$[\d,.]+ margin\. Stop 95\.00, which costs about 1\.0% of the account\./)).toBeVisible()
  await page.getByLabel('Target, away').fill('5')
  await move(page, 'Buy').click()
  await expect(page.getByRole('status').filter({ hasText: /^Bought \$/ })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Long 3×' })).toBeVisible()
  await expect(move(page, 'Sell')).toBeDisabled()
  await expectNoHorizontalScroll(page)

  await move(page, 'Next bar').click()
  await bar(page, 1)
  await page.reload()
  await bar(page, 1)
  await expect(page.getByRole('heading', { name: 'Long 3×' })).toBeVisible()
  await move(page, 'Next bar').click()
  await bar(page, 2)
  await move(page, 'Next bar').click() // the wide bar touches both levels
  await expect(page.getByRole('status').filter({ hasText: /^Stopped out at 94\.98: -\$/ })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Long 3×' })).toHaveCount(0)

  await page.getByRole('button', { name: 'End early' }).click()
  await page.getByRole('button', { name: 'End round' }).click()
  await expect(page).toHaveURL(/\/practice\/[\w-]+$/)
  await expect(page.getByRole('heading', { level: 1 })).toContainText('NVIDIA')
  await expect(page.getByText(/^You lost 1\.0%: /)).toBeVisible()
  await expect(page.getByText('Every trade had its stop before it started.')).toBeVisible()
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)

  await page.getByRole('link', { name: 'New round' }).click()
  await expect(page.getByText(/^1 round with a trade so far: too few to tell skill from luck/)).toBeVisible()
  await page.getByRole('link', { name: /^NVIDIA/ }).click()
  await expect(page.getByRole('heading', { level: 1 })).toContainText('NVIDIA')
})

test('the keyboard plays: space is the next bar, B, S and C trade, and typing in a field does neither', async ({ page }) => {
  await page.goto('/practice')
  await page.getByRole('button', { name: 'Start a round' }).click()
  await bar(page, 0)
  await page.keyboard.press('Space')
  await bar(page, 1)
  await page.keyboard.press('s')
  await expect(page.getByRole('heading', { name: 'Short 3×' })).toBeVisible()
  await page.keyboard.press('Space') // not a second Sell
  await bar(page, 2)
  await page.getByLabel('Stop', { exact: true }).press('c')
  await expect(page.getByRole('heading', { name: 'Short 3×' })).toBeVisible()
  await page.getByRole('heading', { name: 'Short 3×' }).click()
  await page.keyboard.press('c')
  await expect(page.getByRole('status').filter({ hasText: /^Closed at/ })).toBeVisible()
})

test.describe('another device', () => {
  test.use({ allowedErrors: [httpError(409)] })
  test('a step taken elsewhere is not taken again', async ({ page }) => {
    await page.goto('/practice')
    await page.getByRole('button', { name: 'Start a round' }).click()
    await bar(page, 0)
    const { round } = await (await page.request.get(`${API_URL}/api/practice`)).json()
    expect((await page.request.post(`${API_URL}/api/practice/rounds/${round.id}/steps`, { data: { version: 1, action: 'next' } })).ok()).toBe(true)
    await move(page, 'Next bar').click()
    await expect(page.getByText(/^The round had moved on, here or on another device/)).toBeVisible()
    await bar(page, 1)
  })
})
