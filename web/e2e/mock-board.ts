// The board of stock perps and the real cost of an order for the mock API (contracts "Order cost" and "Board").
// Numbers follow from each asset's place in the list, so they never change between runs.
import type { Board, BoardRow } from '../src/lib/board'
import type { OrderCost } from '../src/lib/orderCost'
import type { Asset } from '../src/lib/types'

type Ctx = { s: { positions?: Map<string, { qty: number }> }; q: URLSearchParams }
type On = (method: string, path: string, handler: (c: Ctx) => unknown) => unknown

const FEE = 0.00032
/** The mock's book: `STEP` of the price between one level and the next, `LEVEL` dollars at each, `DEEP` levels a side. */
const STEP = 0.0002
const LEVEL = 20_000
const DEEP = 100

/** What `notional` walks through: the average distance from the middle, as a fraction. */
function away(notional: number) {
  let [left, sum] = [notional, 0]
  for (let i = 1; i <= DEEP && left > 0; i++) {
    const take = Math.min(left, LEVEL)
    sum += take * STEP * i
    left -= take
  }
  return left > 0 ? null : sum / notional
}

export function registerBoard(on: On, assets: Asset[], refuse: (status: number, code: string, message: string) => Error) {
  const perps = assets.filter((a) => a.class !== 'crypto' && !a.quoteFeed)

  on('GET', '/api/market/order-cost', ({ q }): OrderCost => {
    const [symbol, side, notional, asked] = [q.get('symbol') ?? '', q.get('side'), Number(q.get('notional')), Number(q.get('leverage'))]
    const asset = assets.find((a) => a.symbol === symbol)
    if (!asset || (side !== 'buy' && side !== 'sell') || !(notional > 0) || !(asked >= 1)) throw refuse(400, 'bad_request', 'notional must be a number of dollars above 0 and at most 1,000,000,000.')
    const none: OrderCost = { symbol, side, notional, leverage: asked, venue: '', contract: '', reason: '', book: null, fits: null, fitsUsd: 0, truncated: false, entry: null, feeRatePct: null, feeEstimated: false, feeUsd: null, roundTrip: null, smallestUsd: null }
    if (asset.quoteFeed || symbol === 'UNI') return { ...none, reason: 'Neither PopDEX nor Binance lists this, so there is no order book to read.' }
    const mid = asset.price
    const book = { bid: mid * (1 - STEP), ask: mid * (1 + STEP), mid, spreadUsd: mid * STEP * 2, spreadPct: STEP * 200, asOf: new Date(Date.now() - 2000).toISOString(), ageSeconds: 2 }
    const priced = { ...none, venue: 'PopDEX', contract: `${symbol}USDT`, book, feeRatePct: FEE * 100 }
    const slip = away(notional)
    if (slip == null) return { ...priced, fits: false, fitsUsd: LEVEL * DEEP, truncated: true, reason: 'The order book is too thin for this size, so the cost is unknown.' }
    const way = side === 'buy' ? 1 : -1
    const fees = notional * 2 * FEE
    const usd = notional * slip * 2 + fees
    const margin = (notional * (1 + way * slip)) / asked
    return {
      ...priced,
      fits: true,
      entry: { avg: mid * (1 + way * slip), slippagePct: slip * 100, slippageUsd: notional * slip, levels: Math.ceil(notional / LEVEL) },
      feeUsd: notional * (1 + way * slip) * FEE,
      roundTrip: { usd, pct: (usd / notional) * 100, feesUsd: fees, margin, ofMarginPct: (usd / margin) * 100, breakEvenPct: (usd / notional) * 100 },
    }
  })

  on('GET', '/api/board', ({ s }): Board => {
    const at = new Date()
    const row = (a: Asset, i: number): BoardRow => {
      const maxLeverage = [20, 10, 20, 50, 10, 25][i % 6]
      const [liquidationPct, normalDayPct] = [86 / maxLeverage, 0.8 + (i % 7) * 0.55]
      const index = !a.localCurrency || a.symbol === 'JP225' || a.symbol === 'KR200'
      const open = a.region === 'us'
      return {
        symbol: a.symbol, name: a.name, kind: a.class === 'index' ? 'index' : /ETF/.test(a.name) ? 'etf' : 'stock', region: a.region ?? '', exchange: a.sessionVenue ?? '',
        venue: 'popdex', contract: `${a.symbol}USDT`, confirmed: true,
        price: a.price, changePct: a.change24hPct * (i % 3 ? 1 : -1), volumeUsd: a.volume24hUsd * (1 + ((i * 7) % 11)), openInterestUsd: 4e6 * (1 + ((i * 5) % 13)),
        fundingDayPct: 0.012 * ((i % 5) - 1), fundingYearPct: 4.38 * ((i % 5) - 1), fundingHours: 1, nextFundingAt: null,
        maxLeverage, maxLeverageUsd: 50_000, termsEstimated: false, liquidationPct, normalDayPct, normalDayOf: index ? 'perp' : 'stock', sessions: 60, sessionsPast: Math.round(Math.max(24 - (liquidationPct / normalDayPct) * 8, 0)),
        basisPct: index ? null : ((i % 9) - 4) * 0.21, basisDay: index ? '' : '2026-10-12',
        session: open ? 'open' : 'closed', changesAt: new Date(at.getTime() + (open ? 3 : 14) * 3_600_000).toISOString(),
        paper: !!s.positions?.get(a.symbol)?.qty, real: false, watched: a.symbol === 'NVDA',
        why: index ? { basisPct: 'There is no stock price to compare it with here.' } : {},
      }
    }
    return {
      rows: perps.map(row),
      venues: [{ venue: 'popdex', name: 'PopDEX', ok: true, message: '' }, { venue: 'binance-futures', name: 'Binance', ok: false, message: "Binance's stock perps are turned off on this server." }],
      at: at.toISOString(),
      reading: 0,
    }
  })
}
