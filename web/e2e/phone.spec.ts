// Every page as a phone shows it. The pages come from the app's own map (nav.ts) and its routes (App.tsx), so a new page is
// measured without a line here; a new route with a parameter needs an example address below, and says so when it has none.
import { readFileSync } from 'node:fs'
import { NAV } from '../src/components/layout/nav'
import { JOURNAL_NOW } from '../src/test/journal'
import { expect, httpError, test, type Page } from './fixtures'
import { API_URL, LEGACY_STRATEGY, SEED } from './mock-api'
import { phoneProblems } from './phone-measures'

const EXAMPLES: Record<string, string[]> = {
  '/chat/:chatId': [`/chat/${SEED.chat}`],
  '/trade/:symbol': ['/trade/NVDA'],
  '/forecasts/:id': [`/forecasts/${SEED.forecast}`],
  '/strategies/arena/:id': [`/strategies/arena/${SEED.run}`],
  '/strategies/:id': [`/strategies/${LEGACY_STRATEGY}`],
  '/portfolios/:id': [`/portfolios/${SEED.portfolio}`],
  '/journal/trades/:id': [], // its id is made with the trade: the journal's test below opens one
  '/ideas/:symbol': ['/ideas/META'],
  '/ideas/reasons/:id': [], // the test of the reasons below opens one
  '/practice/:id?': ['/practice'], // a round has a test below
}
const TABS = ['/signals?tab=alerts', '/forecasts?tab=markets', '/strategies?tab=top', '/strategies?tab=arena']
const SIGNED_OUT = ['/login']

const routes = [...readFileSync(new URL('../src/App.tsx', import.meta.url), 'utf8').matchAll(/<Route path="([^"]+)" element=\{<(\w+)/g)]
  .filter(([, , element]) => element !== 'Navigate')
  .map(([, path]) => (path!.startsWith('/') ? path! : `/${path}`))
const noExample = routes.filter((r) => r.includes(':') && !EXAMPLES[r])
const PAGES = [
  ...new Set([
    ...NAV.flatMap((group) => group.items.map((item) => item.to)),
    ...routes.flatMap((r) => (r === '/*' ? ['/no-such-page'] : r.includes(':') ? (EXAMPLES[r] ?? []) : SIGNED_OUT.includes(r) ? [] : [r])),
    ...TABS,
  ]),
]

const post = async (page: Page, path: string, data: object = {}) => expect((await page.request.post(API_URL + path, { data })).ok(), path).toBe(true)
/** A 20× long with a stop and a 10× short without one, under the perp exchange's rules. */
const holdPerps = async (page: Page) => {
  await post(page, '/api/portfolio/reset', { mode: 'perp' })
  await post(page, '/api/orders', { symbol: 'NVDA', side: 'buy', notional: 60_000, leverage: 20, stopLoss: 171 })
  await post(page, '/api/orders', { symbol: 'SOL', side: 'sell', notional: 20_000, leverage: 10 })
}
const settled = async (page: Page) => {
  await expect(page.getByRole('heading').first()).toBeVisible()
  await page.waitForLoadState('networkidle')
  // Jumps to where every animation ends: waiting for them to play hung once, and only the end is measured.
  await page.evaluate(() => document.getAnimations().filter((a) => a.effect?.getTiming().iterations !== Infinity).forEach((a) => a.finish()))
}
const measured = async (page: Page) => {
  await settled(page)
  expect(await phoneProblems(page)).toEqual([])
}

test.skip(({ isMobile }) => !isMobile, 'phones only')
test.beforeEach(({ page }) => page.emulateMedia({ reducedMotion: 'reduce' }))

test('every route with a parameter has an example address here', { tag: '@mobile' }, () => {
  expect(routes.length).toBeGreaterThan(20)
  expect(noExample, 'add an address for these to EXAMPLES').toEqual([])
})

for (const path of PAGES)
  test(`${path} works on a phone`, { tag: '@mobile' }, async ({ page }) => {
    await holdPerps(page)
    await page.goto(path)
    await test.step('375 px, light', () => measured(page))
    await page.setViewportSize({ width: 360, height: 640 })
    await page.emulateMedia({ colorScheme: 'dark' })
    await test.step('360 px, dark', () => measured(page))
  })

test.describe('signed out', () => {
  test.use({ signedIn: false, allowedErrors: [httpError(401)] })
  for (const path of SIGNED_OUT) test(`${path} works on a phone`, { tag: '@mobile' }, async ({ page }) => {
    await page.goto(path)
    await measured(page)
  })
})

test('a filled journal and one of its trades work on a phone', { tag: '@mobile' }, async ({ page }) => {
  await post(page, '/__e2e/journal-fixture', { scenario: 'many' })
  await page.goto('/journal')
  await measured(page)
  await page.locator('a[href^="/journal/trades/"]').first().click()
  await expect(page).toHaveURL(/\/journal\/trades\//)
  await measured(page)
})

test('the review of an exit works on a phone', { tag: '@mobile' }, async ({ page }) => {
  await page.clock.install({ time: new Date(JOURNAL_NOW) })
  await post(page, '/__e2e/exit-fixture')
  await page.goto('/journal/trades/p_33333333-0000-4000-8000-000000000001')
  await page.getByText('What this rests on').click()
  await measured(page)
})

test('the reasons and one of them work on a phone', { tag: '@mobile' }, async ({ page }) => {
  const { ids } = (await (await page.request.post(`${API_URL}/__e2e/reasons`, { data: {} })).json()) as { ids: Record<string, string> }
  await page.goto('/ideas/reasons')
  await measured(page)
  await page.goto(`/ideas/reasons/${Object.values(ids)[0]}`)
  await measured(page)
})

test('a round of practice works on a phone', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/practice')
  await page.getByRole('button', { name: 'Start a round' }).click()
  await expect(page.getByText('Bar 0 of ')).toBeVisible()
  await measured(page)
})

for (const exchange of ['Binance', 'Bitget'])
  test(`the key of a ${exchange} account works on a phone`, { tag: '@mobile' }, async ({ page }) => {
    await page.goto('/live')
    await page.getByRole('button', { name: exchange, exact: true }).click()
    await expect(page.getByLabel('Secret key')).toBeVisible()
    await measured(page)
  })

test('followed real trades work on a phone', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/live')
  await page.getByLabel('Your PopDEX wallet address').fill('0x1234567890abcdef1234567890abcdef12345678')
  await page.getByRole('button', { name: 'Follow this account' }).click()
  await page.getByRole('button', { name: /^Details/ }).first().click()
  await measured(page)
})

// What opens on top of a page: [name, page, the button that opens it].
const OPENS: [string, string, string | RegExp][] = [
  ['the list of all pages', '/today', 'More'],
  ['the notifications', '/today', /^Notifications/],
  ['the past chats', '/', 'Chats'],
  ['a price alert', '/trade/BTC', /Set alert/],
  ['the market search', '/trade/BTC', /^Switch market/],
  ['the order ticket', '/trade/BTC', 'Open the manual ticket'],
  ['the perp order ticket', '/trade/NVDA', 'Open the manual ticket'],
  ['a new start of the paper account', '/account', 'Reset portfolio'],
  ['an autopilot', `/strategies/${LEGACY_STRATEGY}`, /^Deploy/],
  ['a copy plan', '/strategies?tab=arena', /^Copy \(paper\)/],
  ['the decisions of an agent', '/strategies?tab=arena', /^View decisions/],
  ['the settings of the journal', '/journal', 'Journal settings'],
  ['a report date', '/calendar', /Add date/],
]
for (const [name, path, button] of OPENS)
  test(`${name} works on a phone`, { tag: '@mobile' }, async ({ page }) => {
    await holdPerps(page)
    await page.goto(path)
    await page.getByRole('button', { name: button }).first().click()
    await measured(page)
  })

test('the measures see what they are for', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/account/rules')
  await settled(page)
  await page.evaluate(() => {
    document.getElementById('main')!.firstElementChild!.insertAdjacentHTML(
      'afterbegin',
      `<div style="font-size:16px"><p style="font-size:9px">tiny words</p><p style="color:#bbb;background:#fff">pale words</p>
       <p style="width:40px;overflow:hidden;white-space:nowrap">$123,456.78</p><button style="width:20px;height:20px;overflow:hidden">x</button>
       <input aria-label="small field" style="font-size:13px;height:44px"><p style="width:600px">wide words</p></div>`,
    )
  })
  const found = (await phoneProblems(page)).join('\n')
  for (const problem of ['9 px text: tiny words', 'contrast 1.9: pale words', 'cut-off number: $123,456.78', '20×20 target: x', '13 px field: small field', 'off the screen: wide words', 'the main scrolls sideways'])
    expect(found).toContain(problem)
})

test('a position is closed by thumb, and only on a second tap', { tag: '@mobile' }, async ({ page }) => {
  await holdPerps(page)
  await page.goto('/account')
  const card = page.getByRole('listitem', { name: 'NVDA long', exact: true })
  await expect(card).toContainText('Long · 20×')
  await expect(card).toContainText('No NVDA price alone liquidates the account.')
  await expect(page.getByRole('listitem', { name: 'SOL short', exact: true })).toContainText(/Liquidation [\d.]+% away at \$/)
  await expect(card.getByRole('button', { name: /^Edit stop.* for NVDA/ })).toContainText('$171.00')

  const close = card.getByRole('button', { name: 'Close NVDA position at market' })
  await close.click()
  const ask = card.getByRole('group', { name: 'Close NVDA?' })
  await ask.getByRole('button', { name: 'Keep it' }).click()
  await expect(card).toBeVisible()
  await close.click()
  await ask.getByRole('button', { name: 'Close now' }).click()
  await expect(card).toHaveCount(0)
  await expect(page.getByRole('listitem', { name: 'SOL short', exact: true })).toBeVisible()
})

test('a field in use stays above the bottom bars when the keyboard takes half the screen', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/trade/BTC')
  await page.getByRole('button', { name: 'Open the manual ticket' }).click()
  await page.setViewportSize({ width: 375, height: 420 })
  for (const name of [/^Amount/, 'Stop loss', 'Take profit']) {
    const field = page.getByLabel(name).first()
    await field.focus()
    await expect
      .poll(() => field.evaluate((el) => { const r = el.getBoundingClientRect(); return document.elementFromPoint(r.left + r.width / 2, r.bottom - 4) === el }))
      .toBe(true)
  }
})

/** The page goes to the background, `ms` pass on the app's clock, and it comes back. */
const leaveFor = async (page: Page, ms: number) => {
  const turn = (hidden: boolean) =>
    page.evaluate((h) => {
      Object.defineProperty(document, 'hidden', { configurable: true, get: () => h })
      document.dispatchEvent(new Event('visibilitychange'))
    }, hidden)
  await turn(true)
  await page.clock.fastForward(ms)
  await turn(false)
}

test.describe('an app that stays open', () => {
  test.use({ allowedErrors: [httpError(503)] })
  test('after hours away, old prices are called old until new ones are read', { tag: '@mobile' }, async ({ page }) => {
    await page.clock.install()
    await page.goto('/trade/NVDA')
    await settled(page)
    const strip = page.getByText(/^Prices are .* old/)
    await expect(strip).toHaveCount(0)

    let down = true
    await page.route('**/api/market/assets**', (route) => (down ? route.fulfill({ status: 503, json: {} }) : route.fallback()))
    await leaveFor(page, 3 * 3600_000)
    await expect(strip).toHaveText('Prices are 3 h old. Reading new ones…')
    down = false
    await page.getByRole('button', { name: 'Try now' }).click()
    await expect.poll(async () => (await page.clock.runFor(1_000), strip.count())).toBe(0)
  })
})

test('a live price that has gone silent gives way to the one read since', { tag: '@mobile' }, async ({ page, binance }) => {
  await page.clock.install()
  await page.goto('/trade/BTC')
  await expect.poll(() => binance.length).toBe(1)
  const price = page.locator('[title="Binance spot last price"]')
  binance[0]!.send(JSON.stringify({ k: { t: Date.now(), o: '84213.2', h: '90100', l: '84100', c: '90000', v: '12.5' } }))
  await expect(price).toHaveText('$90,000.00')
  await page.clock.runFor(60_000)
  await expect(price).toHaveText('$84,213.20')
})

test('a page left for an hour starts over, and one with something typed on it does not', { tag: '@mobile' }, async ({ page }) => {
  await page.clock.install()
  await page.goto('/today')
  await settled(page)
  const again = page.waitForRequest('**/api/today/now', { timeout: 5_000 })
  await leaveFor(page, 3600_000)
  await again

  await page.goto('/live')
  const address = page.getByLabel('Your PopDEX wallet address')
  await address.fill('0x12')
  await leaveFor(page, 3600_000)
  await expect(address).toHaveValue('0x12')
})

test('a pull from the top of a page reads it again', { tag: '@mobile' }, async ({ page }) => {
  await page.goto('/today')
  await settled(page)
  const again = page.waitForRequest('**/api/today/now', { timeout: 5_000 })
  const cdp = await page.context().newCDPSession(page)
  const touch = (type: 'touchStart' | 'touchMove' | 'touchEnd', y?: number) => cdp.send('Input.dispatchTouchEvent', { type, touchPoints: y == null ? [] : [{ x: 180, y }] })
  await touch('touchStart', 100)
  for (let y = 110; y <= 300; y += 10) await touch('touchMove', y)
  await touch('touchEnd')
  await again
})
