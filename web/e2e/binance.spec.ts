import type { VenueStatus } from '../src/lib/binance'
import type { Asset, Instrument } from '../src/lib/types'
import * as fx from '../src/test/fixtures'
import { expect, expectAccessible, expectNoHorizontalScroll, test, type Page } from './fixtures'

const status: VenueStatus = { venue: 'binance-futures', name: 'Binance', state: 'ok', message: '', since: null, retryAt: null, only: 1, also: [{ of: 'NVDA', symbol: 'NVDA@BINANCE', contract: 'NVDAUSDT' }] }

const shots = process.env.BINANCE_SHOTS // a directory for the review screenshots, when set
/** The page as it loads in each theme passes the accessibility check; with a directory to put them in, each is photographed. */
async function check(page: Page, name: string, mobile: boolean) {
  await expectNoHorizontalScroll(page)
  for (const theme of ['light', 'dark']) {
    await page.evaluate((t) => localStorage.setItem('theme', t), theme)
    await page.reload()
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme)
    await expect(page.getByText(/^Perps · /)).toBeVisible()
    await expect(page.getByText('Polled · 30s')).toBeVisible() // the chart's bars are in
    await expectAccessible(page)
    if (shots) await page.screenshot({ path: `${shots}/${name}-${mobile ? 'phone' : 'desktop'}-${theme}.png` })
  }
}

/** Answers as a server that Binance serves does: KO priced there alone, and NVDA there too. */
async function withBinance(page: Page, over: Partial<VenueStatus> = {}) {
  await page.route('**/api/market/venues', (r) => r.fulfill({ json: { venues: [{ ...status, ...over }] } }))
  if (over.state) return
  const row = (nvda: Asset, symbol: string, name: string, price: number): Asset => ({
    ...nvda, symbol, name, price, pair: `binance-futures:${symbol.split('@')[0]}USDT`, venue: 'binance-futures', range24hSource: 'ticker', underlying: `${symbol.split('@')[0]} common share` })
  await page.route('**/api/market/assets*', async (r) => {
    const res = await r.fetch()
    const { assets } = (await res.json()) as { assets: Asset[] }
    const q = new URL(r.request().url()).searchParams
    const nvda = assets.find((a) => a.symbol === 'NVDA')
    if (nvda && q.get('with') === 'KO') assets.push(row(nvda, 'KO', 'Coca-Cola', 71.2))
    if (nvda && q.get('with') === 'NVDA@BINANCE') assets.push(row(nvda, 'NVDA@BINANCE', 'NVIDIA', nvda.price * 1.001))
    await r.fulfill({ response: res, json: { assets } })
  })
  const asNvda = (url: string) => {
    const at = new URL(url)
    const symbol = at.searchParams.get('symbol')
    at.searchParams.set('symbol', 'NVDA')
    return symbol === 'KO' || symbol === 'NVDA@BINANCE' ? at.href : null
  }
  await page.route('**/api/market/candles*', (r) => r.continue({ url: asNvda(r.request().url()) ?? undefined })) // the mock's NVDA bars
  await page.route('**/api/copilot/desk*', (r) => r.continue({ url: asNvda(r.request().url()) ?? undefined }))
  await page.route('**/api/market/derivatives*', (r) => (asNvda(r.request().url()) ? r.fulfill({ json: { derivatives: {
    ...fx.derivatives({ symbol: 'NVDA@BINANCE', markPrice: 180.18, venue: 'Binance' }), fundingIntervalHours: 8, nextFundingAt: new Date(Date.now() + 5 * 3600_000).toISOString() } } }) : r.continue()))
  await page.route('**/api/market/instruments', async (r) => {
    const res = await r.fetch()
    const { instruments } = (await res.json()) as { instruments: Instrument[] }
    const nvda = instruments.find((i) => i.symbol === 'NVDA')!
    instruments.push({ ...nvda, symbol: 'KO', pair: 'binance-futures:KOUSDT', name: 'Coca-Cola', venue: 'binance-futures', yahoo: 'KO', listed: true })
    await r.fulfill({ response: res, json: { instruments } })
  })
}

test('a stock can be read at either exchange, and one only Binance prices opens as its perp', { tag: '@mobile' }, async ({ page, isMobile }) => {
  await withBinance(page)
  await page.goto('/trade/NVDA')
  const pick = page.getByRole('navigation', { name: 'Exchange that prices it' })
  await expect(pick.getByRole('link', { name: 'Hyperliquid' })).toHaveAttribute('aria-current', 'page')
  expect((await pick.getByRole('link', { name: 'Binance' }).boundingBox())!.height).toBeGreaterThanOrEqual(44)
  await pick.getByRole('link', { name: 'Binance' }).click()
  await expect(page).toHaveURL(/\/trade\/NVDA@BINANCE$/)
  await expect(page.getByText('NVDA@BINANCE · Binance perp')).toBeVisible()
  await expect(page.getByText('Perps · Binance')).toBeVisible()
  await check(page, 'nvda-binance', isMobile)

  await page.goto('/trade/KO')
  await expect(page.getByRole('heading', { level: 1, name: 'Coca-Cola' })).toBeVisible()
  await expect(page.getByText('KO · Binance perp')).toBeVisible()
  await expect(pick).toHaveCount(0)
})

test('a server Binance does not serve says so in one line and prices the stock as before', { tag: '@mobile' }, async ({ page, isMobile }) => {
  await withBinance(page, { state: 'restricted', message: "Binance doesn't serve this server's location.", only: 0, also: [] })
  await page.goto('/trade/NVDA')
  await expect(page.getByText("Binance doesn't serve this server's location. NVDA is priced at Hyperliquid.")).toHaveCount(1)
  await expect(page.getByText('NVDA · Hyperliquid perp')).toBeVisible()
  await check(page, 'restricted', isMobile)
})
