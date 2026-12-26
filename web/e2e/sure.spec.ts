import { API_URL } from './mock-api'
import { expect, expectAccessible, expectNoHorizontalScroll, test, type Page } from './fixtures'
import { JOURNAL_NOW } from '../src/test/journal'

const shots = process.env.SURE_SHOTS // a directory for the review screenshots, when set
const shot = async (page: Page, name: string, of?: string) => {
  if (!shots) return
  if (of) await page.getByText(of, { exact: true }).last().evaluate((el) => el.scrollIntoView({ block: 'center' }))
  await page.waitForTimeout(300)
  await page.screenshot({ path: `${shots}/${name}-${page.viewportSize()!.width}.png` })
}
const post = async (page: Page, path: string, data: object) => expect((await page.request.post(API_URL + path, { data })).ok()).toBe(true)

test.beforeEach(async ({ page, isMobile }) => {
  if (isMobile) await page.setViewportSize({ width: 375, height: 812 })
})

test('how sure: one tap on the ticket, kept by the order that waits', { tag: '@mobile' }, async ({ page }) => {
  await post(page, '/api/portfolio/reset', {})
  await page.goto('/trade/SOL')
  await page.getByRole('button', { name: 'Manual', exact: true }).click()
  await page.getByLabel('Amount (USD)').fill('3000')
  const ask = page.getByRole('group', { name: 'How sure are you?' })
  const phone = page.viewportSize()!.width < 640
  const boxes = await Promise.all((await ask.getByRole('button').all()).map((b) => b.boundingBox()))
  expect(boxes).toHaveLength(7)
  for (const b of boxes) {
    expect(b!.y).toBe(boxes[0]!.y) // one row
    if (phone) expect(Math.min(b!.height, b!.width)).toBeGreaterThanOrEqual(40)
  }
  await ask.getByRole('button', { name: '70%' }).click()
  await shot(page, 'ticket', 'How sure are you?')
  await expectNoHorizontalScroll(page)
  await expectAccessible(page)

  await page.getByRole('button', { name: 'Limit', exact: true }).click()
  await page.getByRole('button', { name: /^Place limit buy/ }).click()
  await expect(page.getByRole('region', { name: 'Open orders' })).toContainText('you said 70%')
  await expect(ask.getByRole('button', { name: '70%' })).toHaveAttribute('aria-pressed', 'false')
  await shot(page, 'waiting', 'you said 70%')
  await page.getByRole('button', { name: 'Steps', exact: true }).click()
  await expect(ask).toBeVisible()
  await shot(page, 'steps', 'How sure are you?')

  await post(page, '/api/orders', { symbol: 'SOL', side: 'buy', notional: 500 })
  await page.reload()
  await page.getByRole('button', { name: 'Manual', exact: true }).click()
  await page.getByLabel('Amount (USD)').fill('3000')
  await expect(page.getByRole('button', { name: 'Confirm buy (paper)' })).toBeEnabled()
  await expect(ask).toHaveCount(0) // this one adds to a position
})

for (const scheme of ['light', 'dark'] as const)
  test(`how sure: said on a new trade, and held against what happened (${scheme})`, { tag: '@mobile' }, async ({ page }) => {
    await page.clock.install({ time: new Date(JOURNAL_NOW) })
    await page.emulateMedia({ colorScheme: scheme })
    await post(page, '/__e2e/sure-fixture', { early: false })
    await page.goto('/journal?tab=patterns')
    await expect(page.getByRole('heading', { name: 'How sure you were' })).toBeVisible()
    await expect(page.getByText(/^When you said 80%, it worked \d+% of the time \(\d+ of \d+\)\.$/)).toBeVisible()
    await expect(page.getByText(/^Your score is/)).toContainText('your own average')
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)
    await shot(page, `panel-${scheme}`, 'You said 80%')
    await shot(page, `score-${scheme}`, 'All together, 73% on average')

    await page.goto('/journal/trades/p_22222222-0000-4000-8000-000000000001')
    const ask = page.getByRole('group', { name: 'How sure are you?' })
    await ask.getByRole('button', { name: '60%' }).click()
    await expect(ask.getByRole('button', { name: '60%' })).toHaveAttribute('aria-pressed', 'true')
    await expectAccessible(page)
    await expectNoHorizontalScroll(page)
    await shot(page, `trade-${scheme}`, 'How sure are you?')
    await page.clock.runFor(4 * 60_000)
    await expect(ask).toHaveCount(0)
    await expect(page.getByText(/^You gave it a 60% chance/)).toContainText('It is still open.')
    await shot(page, `stands-${scheme}`, 'How sure you were')
  })

test('how sure: too few answers, and the real side apart', { tag: '@mobile' }, async ({ page }) => {
  await page.clock.install({ time: new Date(JOURNAL_NOW) })
  await post(page, '/__e2e/sure-fixture', { early: true })
  await page.goto('/journal?tab=patterns')
  await expect(page.getByText(/^8 closed trades have an answer\. From 20 on/)).toBeVisible()
  await shot(page, 'early', 'How sure you were')
  await page.goto('/journal/trades/r_popdex:9f2c:7')
  await page.getByRole('group', { name: 'How sure are you?' }).getByRole('button', { name: '40%' }).click()
  await expect(page.getByText(/until .*After that it stands/)).toBeVisible()
  await shot(page, 'real', 'How sure are you?')
  await page.goto('/journal?tab=patterns&account=real')
  await expect(page.getByText(/^No closed trade has an answer yet/)).toBeVisible()
})
