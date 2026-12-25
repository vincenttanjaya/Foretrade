// The trader's own levels and drawings on the Trade chart: a stop dragged with the mouse, one moved with a finger, and
// drawings that survive a reload and another interval. CHART_SHOTS names a directory for review shots.
import { API_URL } from './mock-api'
import { expect, expectNoHorizontalScroll, httpError, test, type Locator, type Page } from './fixtures'

const shots = process.env.CHART_SHOTS
const shot = async (page: Page, name: string) => {
  if (shots) await page.screenshot({ path: `${shots}/${name}.png` })
}
const chart = (page: Page) => page.locator('canvas').first()
const tools = (page: Page) => page.getByRole('group', { name: 'Chart tools' })
const middle = async (l: Locator) => {
  const b = (await l.boundingBox())!
  return { x: b.x + b.width / 2, y: b.y + b.height / 2 }
}
const stopChip = (page: Page) => page.getByRole('button', { name: /^Stop at \$/ })

/** The mock account is long ETH; this gives it a stop a little under the price, whatever its last test left. */
async function open(page: Page) {
  await page.goto('/trade/ETH')
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
  await tools(page).getByRole('button', { name: /^Levels/ }).click()
  await page.getByRole('button', { name: /^(Set|Move) stop/ }).click()
  const bar = page.getByRole('group', { name: 'Stop level' })
  const input = bar.getByRole('spinbutton', { name: 'Stop price' })
  await input.fill('2800')
  await bar.getByRole('button', { name: /^(Set|Move) stop$/ }).click()
  await expect(stopChip(page)).toHaveAccessibleName(/^Stop at \$2,800\.00/)
  await tools(page).getByRole('button', { name: /^Levels/ }).click()
  await chart(page).scrollIntoViewIfNeeded()
}

test('the stop follows the mouse and moves once confirmed', async ({ page, isMobile }) => {
  test.skip(isMobile, 'a mouse')
  await open(page)
  const from = await middle(stopChip(page))
  await page.mouse.move(from.x, from.y)
  await page.mouse.down()
  await page.mouse.move(from.x + 30, from.y - 12, { steps: 4 })
  await shot(page, 'drag-desktop')
  await page.mouse.up()
  const bar = page.getByRole('group', { name: 'Stop level' })
  await expect(bar).toContainText(/Move stop to \$2,8\d\d\.\d\d, risk \$\d+/)
  await expect(stopChip(page)).toHaveAccessibleName(/^Stop at \$2,800\.00/) // asked, not yet moved
  await bar.getByRole('button', { name: 'Move stop' }).click()
  await expect(page.getByText(/^Stop moved to \$2,8\d\d\.\d\d \(paper\)$/)).toBeVisible()
  await expect(stopChip(page)).not.toHaveAccessibleName(/^Stop at \$2,800\.00/)
})

test.describe('refused', () => {
  test.use({ allowedErrors: [httpError(400)] }) // Chrome logs the refused move
  test('a stop its trail holds goes back when it is dragged looser, and says why', async ({ page, isMobile }) => {
    test.skip(isMobile, 'a mouse')
    await open(page)
    const trailed = await page.request.put(`${API_URL}/api/portfolio/positions/ETH/exits`, { data: { trail: { pct: 5 } } })
    expect(trailed.ok()).toBe(true)
    await page.request.post(`${API_URL}/__e2e/look`, { data: { symbol: 'ETH', price: 3100 } }) // a rise the trail follows
    await page.reload()
    await expect(stopChip(page)).toHaveAccessibleName(/^Stop at \$2,945\.00/) // 5% under it
    await chart(page).scrollIntoViewIfNeeded()
    const from = await middle(stopChip(page))
    await page.mouse.move(from.x, from.y)
    await page.mouse.down()
    await page.mouse.move(from.x, from.y + 14, { steps: 4 })
    await page.mouse.up()
    const bar = page.getByRole('group', { name: 'Stop level' })
    await bar.getByRole('button', { name: 'Move stop' }).click()
    await expect(bar.getByRole('alert')).toHaveText("A trailing stop holds this position's stop at $2,945.00. Change or remove the trailing stop to loosen it.")
    await expect(bar).toContainText('Stop $2,945.00')
    await expect(page.getByRole('slider', { name: 'Stop price' })).toHaveAttribute('aria-valuenow', '2945')
    await shot(page, 'refused-desktop')
  })
})

/** A finger that goes down, moves and lifts. */
async function swipe(page: Page, from: { x: number; y: number }, dy: number, during?: () => Promise<void>) {
  const cdp = await page.context().newCDPSession(page)
  const send = (type: 'touchStart' | 'touchMove' | 'touchEnd', y: number) => cdp.send('Input.dispatchTouchEvent', { type, touchPoints: type === 'touchEnd' ? [] : [{ x: from.x, y }] })
  await send('touchStart', from.y)
  for (let i = 1; i <= 8; i++) await send('touchMove', from.y + (dy * i) / 8)
  await during?.()
  await send('touchEnd', from.y + dy)
}

test('a finger moves the stop by its handle, never while it scrolls the page @mobile', async ({ page, isMobile }) => {
  test.skip(!isMobile, 'a touch screen')
  await open(page)
  const bar = page.getByRole('group', { name: 'Stop level' })
  await swipe(page, await middle(stopChip(page)), -60) // starts on the label, but only scrolls
  await expect(bar).toHaveCount(0)
  await expect(stopChip(page)).toHaveAccessibleName(/^Stop at \$2,800\.00/)

  await stopChip(page).tap()
  const handle = page.getByRole('slider', { name: 'Stop price' })
  const box = (await handle.boundingBox())!
  expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(44)
  const scrolled = await page.evaluate(() => document.getElementById('main')?.scrollTop ?? 0)
  await swipe(page, await middle(handle), -14, () => shot(page, 'drag-phone'))
  expect(await page.evaluate(() => document.getElementById('main')?.scrollTop ?? 0)).toBe(scrolled) // the page stayed put
  await expect(bar).toContainText(/Move stop to \$2,8\d\d\.\d\d, risk \$\d+/)
  await expectNoHorizontalScroll(page)
  await bar.getByRole('button', { name: 'Move stop' }).tap()
  await expect(page.getByText(/^Stop moved to \$2,8\d\d\.\d\d \(paper\)$/)).toBeVisible()
})

test('a drawn line and a note are there on every interval and after a reload, and undo brings a deleted one back @mobile', async ({ page }) => {
  await page.goto('/trade/SOL')
  const box = async () => (await chart(page).boundingBox())!
  await expect(chart(page)).toBeVisible()
  await tools(page).getByRole('button', { name: 'Draw' }).click()
  const draw = page.getByRole('region', { name: 'Draw' })
  await draw.getByRole('button', { name: 'Trend' }).click()
  await chart(page).scrollIntoViewIfNeeded()
  let b = await box()
  await page.mouse.click(b.x + 60, b.y + 200)
  await expect(page.getByRole('status').filter({ hasText: 'Now the second point.' })).toBeVisible()
  await page.mouse.click(b.x + 200, b.y + 120)
  const list = draw.getByRole('list', { name: 'Drawings' })
  await expect(list.getByRole('listitem')).toHaveCount(1)

  await draw.getByRole('button', { name: 'Note' }).click()
  await chart(page).scrollIntoViewIfNeeded()
  b = await box()
  await page.mouse.click(b.x + 90, b.y + 90)
  await page.getByRole('textbox', { name: 'Note' }).fill('Sold too early here')
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(list.getByRole('listitem')).toHaveCount(2)
  await shot(page, `draw-${page.viewportSize()!.width}`)

  await page.reload()
  await tools(page).getByRole('button', { name: 'Draw' }).click()
  await expect(list).toContainText('Sold too early here')
  await page.getByRole('group', { name: 'Chart interval' }).getByRole('button', { name: '1d' }).click()
  await expect(list.getByRole('listitem')).toHaveCount(2)

  await list.getByRole('button', { name: /^Delete note/ }).click()
  await expect(list.getByRole('listitem')).toHaveCount(1)
  await draw.getByRole('button', { name: 'Undo' }).click()
  await expect(list).toContainText('Sold too early here')
  await expectNoHorizontalScroll(page)
})

test('a tapped price offers an alert there @mobile', async ({ page }) => {
  await page.goto('/trade/SOL')
  await expect(page.getByText('Live').or(page.getByText(/^H /)).first()).toBeAttached()
  await chart(page).scrollIntoViewIfNeeded()
  const b = (await chart(page).boundingBox())!
  await expect(async () => {
    await page.mouse.click(b.x + 150, b.y + 60)
    await expect(page.getByRole('button', { name: 'Alert me here' })).toBeVisible({ timeout: 500 })
  }).toPass()
  await shot(page, `menu-${page.viewportSize()!.width}`)
  await page.getByRole('button', { name: 'Alert me here' }).click()
  await expect(page.getByText(/^Alert set at \$/)).toBeVisible()
  await expect(page.getByRole('button', { name: /^Alert at \$/ })).toBeVisible()
})
