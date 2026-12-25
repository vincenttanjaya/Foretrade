import { API_URL } from './mock-api'
import { expect, expectAccessible, expectNoHorizontalScroll, test, type Page } from './fixtures'

const post = async (page: Page, path: string, data: object) => expect((await page.request.post(API_URL + path, { data })).ok()).toBe(true)

test('a position’s exits: set a ladder and a trail, watch target 1 move the stop, close part', { tag: '@mobile' }, async ({ page }) => {
  await post(page, '/api/portfolio/reset', {})
  await post(page, '/api/orders', { symbol: 'SOL', side: 'buy', qty: 20, stopLoss: 141 })
  await page.goto('/account')
  await page.getByRole('button', { name: 'Manage SOL position' }).click()
  await page.getByRole('button', { name: 'Three equal steps' }).click()
  await expect(page.getByLabel('Target 1 in R')).toHaveValue('1')
  await page.getByRole('group', { name: 'Trail kind' }).getByRole('button', { name: 'Percent' }).click()
  await page.getByLabel('Start at profit').fill('10')
  await expect(page.getByText(/A real venue checks all the time/)).toBeVisible()
  for (const name of ['Remove target 1', 'Add a target', 'Save exits', 'Manage SOL position']) {
    const box = await page.getByRole('button', { name }).boundingBox()
    if (page.viewportSize()!.width < 640) expect(box!.height, name).toBeGreaterThanOrEqual(43.9)
  }
  await expectNoHorizontalScroll(page)
  await page.getByRole('button', { name: 'Save exits' }).click()
  const ladder = page.getByRole('list', { name: 'SOL exits' })
  await expect(ladder.getByRole('listitem')).toHaveCount(4)
  await expect(ladder).toContainText('5% trail starts at $165.03')
  await expect(ladder).toContainText('after target 1')

  await post(page, '/__e2e/look', { symbol: 'SOL', price: 159.2 })
  await page.reload()
  await expect(ladder.getByRole('listitem').first()).toContainText('Break-even stop')
  await expect(ladder).toContainText('filled · 6.66 SOL')
  await expect(page.getByRole('main')).toContainText('Target 1 of 3') // the trade history says which exit it was

  await page.getByRole('button', { name: 'Manage SOL position' }).click()
  await page.getByRole('button', { name: '50%', exact: true }).click()
  await page.getByRole('button', { name: 'Close 50% at market (paper)' }).click()
  await expect(page.getByRole('status').filter({ hasText: /^Closed 6\.67 SOL at/ })).toBeVisible()
  await expect(ladder).toContainText('closes 49.9% · 3.33 SOL') // the ladder is resized to what is left
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
})

test('the ticket sends exits with a market order, and closes part of what is held', { tag: '@mobile' }, async ({ page }) => {
  await post(page, '/api/portfolio/reset', {})
  await page.goto('/trade/SOL')
  await page.getByRole('button', { name: 'Manual', exact: true }).click()
  await page.getByLabel('Amount (USD)').fill('3000')
  await page.getByLabel('Stop loss').fill('140')
  await page.getByRole('button', { name: /^Exits/ }).click()
  await page.getByRole('button', { name: 'Three equal steps' }).click()
  await expect(page.getByText(/est\. \+\$/).first()).toBeVisible()
  await expectNoHorizontalScroll(page)
  await page.getByRole('button', { name: 'Confirm buy (paper)' }).click()
  await expect(page.getByRole('list', { name: 'SOL exits' }).getByRole('listitem')).toHaveCount(4)

  await page.getByRole('button', { name: /^Close part/ }).click()
  const part = page.getByRole('region', { name: 'Close part of SOL' })
  await part.getByLabel('Or an exact size').fill('1000')
  await expect(part.getByText(/This only closes, it never flips/)).toBeVisible()
  await part.getByLabel('Or an exact size').fill('5')
  await part.getByRole('button', { name: 'Close 5 SOL at market (paper)' }).click()
  await expect(page.getByRole('status').filter({ hasText: /^Closed 5 SOL at/ })).toBeVisible()
  await expectAccessible(page)
})

test('a limit order carries its exits and an expiry, and lists both until it is cancelled', { tag: '@mobile' }, async ({ page }) => {
  await post(page, '/api/portfolio/reset', {})
  await page.goto('/trade/SOL')
  await page.getByRole('button', { name: 'Manual', exact: true }).click()
  await page.getByRole('button', { name: 'Limit', exact: true }).click()
  await page.getByLabel('Amount (USD)').fill('3000')
  await page.getByLabel('Trigger price').fill('140')
  await page.getByLabel('Stop loss').fill('133')
  await page.getByLabel('Good for').selectOption({ label: '7 days' })
  await page.getByRole('button', { name: /^Exits/ }).click()
  await page.getByRole('button', { name: 'Three equal steps' }).click()
  await expect(page.getByText(/^\$147\.00: sells/)).toBeVisible() // 1R from the trigger, not from the price now
  await page.getByRole('button', { name: 'Place limit buy · $3,000 at $140.00' }).click()
  const orders = page.getByRole('region', { name: 'Open orders' })
  await expect(orders).toContainText(/3 targets · break-even after the first · until /)
  await expectNoHorizontalScroll(page)

  await page.goto('/automations?symbol=SOL')
  await expect(page.getByText(/3 targets · break-even after the first · until /)).toBeVisible()
  await page.goto('/trade/SOL')
  await page.getByRole('button', { name: 'Manual', exact: true }).click()
  await orders.getByRole('button', { name: 'Cancel limit buy at $140.00' }).click()
  await expect(orders).toHaveCount(0)
})

test('a position built in steps shows its averages and liquidation prices before anything is placed', { tag: '@mobile' }, async ({ page }) => {
  await post(page, '/api/portfolio/reset', { mode: 'perp' })
  await page.goto('/trade/NVDA')
  await page.getByRole('button', { name: 'Manual', exact: true }).click()
  await page.getByRole('button', { name: 'Steps', exact: true }).click()
  await page.getByRole('slider', { name: 'Leverage' }).fill('20')
  await page.getByRole('button', { name: '−30%' }).click()
  await page.getByLabel('Total size (USD)').fill('900000')
  const steps = page.getByRole('region', { name: 'What each step does' })
  await expect(steps.getByRole('row')).toHaveCount(5)
  await expect(steps.getByText(/^Your account would be liquidated at about \$[\d,.]+, before step \d/)).toBeVisible()
  await expect(steps.getByText('after liquidation').first()).toBeVisible()

  await page.getByLabel('Total size (USD)').fill('200000')
  await expect(steps.getByText('after liquidation')).toHaveCount(0)
  await expect(steps.getByText(/margin$/)).toHaveCount(4)
  expect((await (await page.request.get(`${API_URL}/api/alerts?status=active`)).json()).alerts).toEqual([]) // nothing placed yet
  await expectNoHorizontalScroll(page)
  await page.getByRole('button', { name: 'Place 4 steps · $200,000 (paper)' }).click()
  await expect(page.getByRole('status').filter({ hasText: /^Step 1 filled at \$[\d,.]+, 3 steps wait/ })).toBeVisible()
  const orders = page.getByRole('region', { name: 'Open orders' })
  await expect(orders.getByRole('listitem')).toHaveCount(3)
  await expect(orders).toContainText('step 4 of 4')
  await expectAccessible(page)
})
