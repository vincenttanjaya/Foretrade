import { API_URL } from './mock-api'
import { expect, expectAccessible, expectNoHorizontalScroll, test, type Page } from './fixtures'

const shots = process.env.WATCH_SHOTS // a folder: keep a picture of each state
const shot = async (page: Page, name: string, target?: ReturnType<Page['locator']>) => {
  if (!shots) return
  await page.waitForTimeout(300)
  await (target ?? page).screenshot({ path: `${shots}/${name}-${page.viewportSize()!.width}.png` })
}
const WALLET = '0x1234567890abcdef1234567890abcdef12345678'
const post = async (page: Page, path: string, data: unknown) => expect((await page.request.post(`${API_URL}${path}`, { data })).ok()).toBe(true)

/** Four real positions, and a leveraged paper one in a stock that is also held for real. */
async function held(page: Page) {
  await post(page, '/api/live/accounts', { venue: 'popdex', address: WALLET, label: 'Main' })
  await post(page, '/api/portfolio/reset', { mode: 'perp' })
  await post(page, '/api/orders', { symbol: 'NVDA', side: 'buy', notional: 100_000, leverage: 10 })
}

test('each position says how the watch sees it, real and paper apart', { tag: '@mobile' }, async ({ page }) => {
  await held(page)
  await page.goto('/live')
  const smsn = page.getByRole('article', { name: 'Real position: SMSN long 20×' })
  const chip = smsn.getByRole('button', { name: /^Watch:/ })
  await expect(chip).toHaveAccessibleName('Watch: 2 things to look at for real SMSN long 20×')
  await expect(page.getByRole('article', { name: /NEWCO/ }).getByRole('button', { name: /^Watch:/ })).toContainText("Can't tell how close it is")
  await expect(page.getByRole('article', { name: /NVDA/ }).getByRole('button', { name: /^Watch:/ })).toContainText('Nothing to say')
  await chip.click()
  await expect(smsn).toContainText('A 4.5% fall liquidates SMSN long 20×.')
  await expect(smsn).toContainText("Do this on the exchange; Foretrade can't.")
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  await shot(page, 'live', smsn)
  await smsn.getByRole('button', { name: '8 hours' }).click()
  await expect(chip).toContainText('quiet until')
  await shot(page, 'live-quiet', smsn)
  await smsn.getByRole('button', { name: 'Speak up again' }).click()
  await expect(chip).not.toContainText('quiet until')

  await page.goto('/account')
  const paper = page.getByRole('button', { name: /^Watch:.*paper NVDA long 10×$/ })
  await expect(paper).toContainText('1 thing to look at')
  await paper.click()
  await expect(page.getByText('NVDA long 10× has no stop.')).toBeVisible()
  await expect(page.getByText("Do this on the exchange; Foretrade can't.")).toHaveCount(0)
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  await shot(page, 'paper', page.locator('.card', { has: page.getByRole('heading', { name: '1 position' }) }).last())
})

test('what the watch speaks up about is set beside the notifications', { tag: '@mobile' }, async ({ page }) => {
  await held(page)
  await page.goto('/live')
  await page.getByRole('button', { name: /^Watch:/ }).first().click()
  await page.getByRole('link', { name: 'What it speaks up about' }).click()
  const card = page.locator('#position-watch')
  await expect(card).toContainText("Watching 5 positions, 4 real and 1 paper. It can't tell how close 1 of them is to liquidation.")
  await expect(card.getByRole('heading', { name: 'When a position needs a look' })).toBeInViewport()
  if (shots) await page.setViewportSize({ width: page.viewportSize()!.width, height: 2400 })
  await shot(page, 'card', card)
  await card.getByLabel('Second warning, percent away').fill('6')
  await expect(card).toContainText('Each step has to be nearer than the one before.')
  await expect(card.getByRole('button', { name: 'Save' })).toBeDisabled()
  await shot(page, 'card-wrong')
  await card.getByLabel('First warning, percent away').fill('9')
  await card.getByRole('checkbox', { name: 'Leverage without a stop' }).uncheck()
  await expect(card.getByLabel('Minutes without a stop')).toHaveCount(0)
  await card.getByRole('button', { name: 'Save' }).click()
  await expect(card.getByRole('status')).toHaveText('Saved. It counts from the next look.')
  await expectAccessible(page)
  await expectNoHorizontalScroll(page)
  await page.reload()
  await expect(card.getByLabel('First warning, percent away')).toHaveValue('9')
  await expect(card.getByRole('checkbox', { name: 'Leverage without a stop' })).not.toBeChecked()
  await card.getByRole('button', { name: 'Use the defaults' }).click()
  await expect(card.getByLabel('First warning, percent away')).toHaveValue('5')
})
