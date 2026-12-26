// The agent about the user's own desk: what its cards say, and that only their buttons change anything.
import { expect, expectAccessible, expectNoHorizontalScroll, httpError, test, type Page } from './fixtures'
import { API_URL } from './mock-api'

const post = async (page: Page, path: string, data: object = {}) => expect((await page.request.post(API_URL + path, { data })).ok()).toBe(true)
const read = async (page: Page, path: string) => (await page.request.get(API_URL + path)).json()
const ask = async (page: Page, text: string) => {
  await page.getByLabel('Message the agent').fill(text)
  await page.keyboard.press('Enter')
}
const ready = (page: Page, button: string) => expect(page.getByRole('button', { name: button })).toBeVisible()
const done = (page: Page, text: string | RegExp) => expect(page.getByRole('status').filter({ hasText: text })).toBeVisible()

test('the holding question opens the plan and a filled-in paper ticket', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/')
  await page.getByRole('button', { name: 'My desk' }).click()
  await page.getByRole('button', { name: /^Can I hold NVDA at 20×/ }).click()
  await expect(page.getByText('78% of past holds')).toBeVisible()
  await expect(page.getByText('Range 66% to 87%')).toBeVisible()
  await expect(page.getByRole('link', { name: 'Fill in the safer paper ticket' })).toHaveAttribute('href', /^\/trade\/NVDA\?side=buy&from=hold&size=2600&lev=3&stop=118$/)
  await expectNoHorizontalScroll(page)
  await expectAccessible(page)
  await page.getByRole('link', { name: 'Open the full plan' }).click()
  await expect(page).toHaveURL(/\/hold\?/)
})

test('exits and a part close wait for their buttons, then land on the paper position', { tag: '@mobile' }, async ({ page }) => {
  const before = (await read(page, '/api/portfolio')).portfolio
  await page.goto('/')
  await ask(page, 'Put a stop and a trail on ETH')
  await ready(page, 'Set exits')
  await expect(page.getByText('Exits · paper')).toBeVisible()
  expect((await read(page, '/api/portfolio')).portfolio.revision).toBe(before.revision) // the card alone changed nothing
  await page.getByRole('button', { name: 'Set exits' }).click()
  await done(page, 'Exits set')
  const eth = (await read(page, '/api/portfolio')).portfolio.positions.find((p: { symbol: string }) => p.symbol === 'ETH')
  expect(eth.stopLoss).toBeGreaterThan(0)
  expect(eth.exits.targets).toHaveLength(1)
  await expectNoHorizontalScroll(page)

  await ask(page, 'Close half my ETH')
  await ready(page, 'Close 50%')
  await page.getByRole('button', { name: 'Close 50%' }).click()
  await done(page, /Closed [\d.]+ ETH at/)
  const after = (await read(page, '/api/portfolio')).portfolio.positions.find((p: { symbol: string }) => p.symbol === 'ETH')
  expect(after.qty).toBeCloseTo(eth.qty / 2, 6)

  await page.reload()
  await done(page, /Closed [\d.]+ ETH at/) // a stored close can't be sent twice
  await expect(page.getByRole('button', { name: 'Close 50%' })).toHaveCount(0)
})

test('a watchlist entry, a rule that waits and a journal note are saved only when confirmed', async ({ page }) => {
  await post(page, '/__e2e/journal-fixture', { scenario: 'few' })
  await page.goto('/')
  await ask(page, 'Watch NVDA for me')
  await ready(page, 'Add to list')
  expect((await read(page, '/api/watchlists')).lists).toHaveLength(0)
  await page.getByRole('button', { name: 'Add to list' }).click()
  await done(page, 'NVDA is on Watchlist')
  expect((await read(page, '/api/watchlists')).lists[0].items[0]).toMatchObject({ symbol: 'NVDA', target: 160, note: 'Wait for a pullback' })

  await ask(page, 'Limit my risk per trade')
  await ready(page, 'Save rule')
  await page.getByRole('button', { name: 'Save rule' }).click()
  await done(page, 'In force now')

  await ask(page, 'Let me risk 3% per trade')
  await expect(page.getByText(/This loosens a limit you set for yourself/)).toBeVisible()
  await page.getByRole('button', { name: 'Save rule' }).click()
  await done(page, 'Counts from')
  const rules = await read(page, '/api/plan/rules')
  expect(rules.rules).toEqual([expect.objectContaining({ key: 'riskPerTrade', value: 1 })]) // today the old one still stands

  await ask(page, 'Note on my last trade')
  await ready(page, 'Save note')
  await page.getByRole('button', { name: 'Save note' }).click()
  await done(page, 'Note saved')
  await page.getByRole('link', { name: 'View the trade' }).click()
  await expect(page.getByText('Bought the breakout late.')).toBeVisible()
})

test.describe('an old card', () => {
  test.use({ allowedErrors: [httpError(409)] }) // Chrome logs the refused change

  test('a watchlist card pressed again after a reload never goes over a newer note', { tag: '@mobile' }, async ({ page }) => {
    await page.goto('/')
    await ask(page, 'Watch NVDA for me')
    await ready(page, 'Add to list')
    await page.getByRole('button', { name: 'Add to list' }).click()
    await done(page, 'NVDA is on Watchlist')
    expect((await page.request.put(`${API_URL}/api/watchlists/default/items/NVDA`, { data: { note: 'My own words', target: 150 } })).ok()).toBe(true)
    await page.reload()
    await page.getByRole('button', { name: 'Add to list' }).click()
    await expect(page.getByRole('alert').filter({ hasText: 'changed after the card was made' })).toBeVisible()
    expect((await read(page, '/api/watchlists')).lists[0].items[0]).toMatchObject({ target: 150, note: 'My own words' })
    await expectNoHorizontalScroll(page)
  })
})
