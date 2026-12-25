import { expect, expectAccessible, expectNoHorizontalScroll, httpError, test } from './fixtures'
import type { Page } from './fixtures'

const shots = process.env.VALUE_SHOTS // a directory for the review screenshots, when set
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
const card = (page: Page, name: string) => page.getByRole('article', { name })

for (const scheme of ['light', 'dark'] as const) {
  test(`the ideas list and one idea in full (${scheme})`, { tag: '@mobile' }, async ({ page, isMobile }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await page.goto('/ideas')
    await expect(page.getByRole('heading', { level: 1, name: 'Conviction ideas' })).toBeVisible()
    await expect(page.getByRole('article')).toHaveCount(4)
    await expect(page.getByRole('button', { name: 'Ideas 4' })).toHaveAttribute('aria-pressed', 'true')
    await expect(card(page, 'Meta')).toContainText('New shares dilute owners')
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)
    if (isMobile) for (const b of await page.getByRole('main').getByRole('button').all())
      if (await b.isVisible()) expect((await b.boundingBox())!.height, await b.innerText()).toBeGreaterThanOrEqual(44)
    await shot(page, `ideas-${scheme}`)

    await card(page, 'Meta').getByRole('link', { name: 'Meta' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Meta' })).toBeVisible()
    await expect(page.getByRole('region', { name: 'Is it cheap for a good reason?' })).toContainText('Look these up yourself')
    await expect(page.getByText(/At 20×, a 5% fall takes the whole margin/)).toHaveCount(1)
    await page.getByRole('button', { name: /Ask why it is down/ }).click()
    await expect(page.getByText('Looks temporary', { exact: true })).toBeVisible({ timeout: 15_000 }) // the intro says "looks temporary" too
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)
    await shot(page, `idea-${scheme}`)
  })
}

test('filters narrow the list, survive a visit to a stock, and can be cleared', async ({ page }) => {
  await page.goto('/ideas')
  await page.getByRole('button', { name: /^All/ }).click()
  await page.getByLabel('Order').selectOption('pe')
  await page.getByLabel('Sector').selectOption('Health care')
  await expect(page.getByRole('article').first()).toHaveAccessibleName('Moderna') // the lowest P/E, and it says why not
  await expect(card(page, 'Moderna')).toContainText('Does not fit')
  await card(page, 'Moderna').getByRole('link').click()
  await expect(page.getByRole('heading', { level: 1, name: 'Moderna' })).toBeVisible()
  await page.goBack()
  await expect(page.getByLabel('Sector')).toHaveValue('Health care')
  await page.getByLabel('Search by name or symbol').fill('nothing here')
  await expect(page.getByText('Nothing matches these filters.')).toBeVisible()
  await page.getByRole('button', { name: 'Clear the filters' }).click()
  await expect(card(page, 'Meta')).toBeVisible()
})

test('a saved idea is kept with the price of that day', async ({ page }) => {
  await page.goto('/ideas')
  await page.getByRole('button', { name: 'Save Pfizer' }).click()
  await expect(page.getByRole('button', { name: 'Remove Pfizer from saved' })).toBeVisible()
  await page.getByRole('button', { name: 'Saved', exact: true }).click()
  await expect(page.getByRole('article')).toHaveCount(1)
  await page.reload()
  await expect(card(page, 'Pfizer')).toBeVisible()
  await card(page, 'Pfizer').getByRole('link').click()
  await expect(page.getByText(/You saved it on .* at USD/)).toBeVisible()
  await page.getByRole('button', { name: 'Saved' }).click()
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeVisible()
})

test('a note charges once, survives leaving the page, and its thesis is tracked in one tap', async ({ page }) => {
  await page.goto('/ideas/META')
  const why = page.getByRole('region', { name: 'Why is it down?' })
  await why.getByRole('button', { name: /3 credits/ }).click()
  await expect(why).toContainText('you can leave this page')
  await page.goto('/ideas')
  await page.goto('/ideas/META')
  await expect(why).toContainText('What happened', { timeout: 15_000 })
  await expect(why.getByRole('link', { name: /^Source 1:/ }).first()).toHaveAttribute('href', 'https://example.com/spending-plan')
  await why.getByRole('button', { name: 'Track this thesis' }).click()
  await why.getByRole('link', { name: 'See it in Automations' }).click()
  await expect(page.getByText('Heavy spending is temporary and the core business keeps growing.')).toBeVisible()
})

test('a failed note says so and returns the credits', async ({ page }) => {
  await page.goto('/ideas/UNH')
  const why = page.getByRole('region', { name: 'Why is it down?' })
  await why.getByRole('button', { name: /3 credits/ }).click()
  await expect(why.getByRole('alert')).toContainText('Your 3 credits were returned.', { timeout: 15_000 })
  await expect(page.getByText('Earnings are falling')).toBeVisible()
})

test.describe('what cannot be judged', () => {
  test.use({ allowedErrors: [httpError(404)] })
  test('says why, for a company without data and for a coin', async ({ page }) => {
    await page.goto('/ideas/AMZN')
    await expect(page.getByText(/It cannot be judged yet\. Yahoo Finance serves no prices for this listing\./)).toBeVisible()
    await page.goto('/ideas/BTC')
    await expect(page.getByText('No company accounts for BTC.')).toBeVisible()
  })
})
