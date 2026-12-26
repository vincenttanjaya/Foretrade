import { describe, expect, it, vi } from 'vitest'
import * as fx from '../test/fixtures'
import { api } from './api'
import { accountDerivatives, feeText, fundingPerDay, maxOrder, previewOrder } from './perp'

const nvda = { symbol: 'NVDA', side: 'buy', price: 200, leverage: 20 } as const

// The numbers are the ones worked by hand in api/internal/paper/perp_test.go (TestPerpMarginByHand).
describe('previewOrder', () => {
  it('opens $400,000 of NVDA at 20× on $100,000', () => {
    const p = previewOrder(fx.flatPerpPortfolio, fx.perpRules, { ...nvda, notional: 400_000 })!
    expect(p.qty).toBeCloseTo(1999.60008, 4)
    expect(p.fee).toBeCloseTo(128, 6)
    expect(p.margin).toBeCloseTo(29_992.0016, 2)
    expect(p.ratioPct).toBeCloseTo(18.1609, 3)
    expect(p.liquidationPrice).toBeCloseTo(156.5356, 3)
    expect(p.fits).toBe(true)
  })

  it('shares the margin with a second, short position', () => {
    const p = previewOrder(fx.perpPortfolio, fx.perpRules, { symbol: 'AAPL', side: 'sell', price: 332, leverage: 10, notional: 300_000 })!
    expect(p.qty).toBeCloseTo(-903.7952, 3)
    expect(p.margin).toBeCloseTo(30_006.0012, 2)
    expect(p.ratioPct).toBeCloseTo((30_222.7953 / 99_636.004) * 100, 3)
    expect(p.liquidationPrice).toBeCloseTo(404.4328, 3)
  })

  it('a close frees the margin, pays the fee and leaves nothing to liquidate', () => {
    const p = previewOrder(fx.perpPortfolio, fx.perpRules, { ...nvda, side: 'sell', notional: 1999.60008 * 199.96 })!
    expect(p).toMatchObject({ qty: 0, ratioPct: null, liquidationPrice: null, fits: true })
    expect(p.margin).toBeCloseTo(-29_992.0016, 2)
  })

  it('a reducing order keeps the leverage of the position, and is allowed whatever the margin', () => {
    const p = previewOrder(fx.perpPortfolio, fx.perpRules, { ...nvda, side: 'sell', leverage: 1, notional: 199_960 })!
    expect(p.qty).toBeCloseTo(999.60008, 4)
    expect(p.margin).toBeCloseTo(-19_996.0008, 2) // the second tier at 10× and a little of the first at the position's 20×, not at the 1× picked
    expect(p.fits).toBe(true)
  })

  it('a small long has no liquidation price of its own', () => {
    expect(previewOrder(fx.flatPerpPortfolio, fx.perpRules, { ...nvda, notional: 1000 })!.liquidationPrice).toBeNull()
  })

  it('is null in a standard account, without a perp or without a price', () => {
    const o = { ...nvda, notional: 1000 }
    expect(previewOrder(fx.portfolio, fx.perpRules, o)).toBeNull()
    expect(previewOrder(fx.flatPerpPortfolio, fx.perpRules, { ...o, symbol: 'KIA' })).toBeNull()
    expect(previewOrder(fx.flatPerpPortfolio, fx.perpRules, { ...o, price: 0 })).toBeNull()
  })
})

// The numbers are the ones worked by hand in api/internal/paper/perp_binance_test.go.
describe('a contract on Binance’s terms', () => {
  const tiers = (rows: [number, number, number][]) => rows.map(([upTo, maxLeverage, maintenanceRate]) => ({ upTo, maxLeverage, maintenanceRate }))
  const binance = { venue: 'Binance' as const, asOf: '2026-11-30', feeRate: 0.0005, wholeTier: true, noClosingFee: true }
  const rules = { ...fx.perpRules, symbols: { ...fx.perpRules.symbols,
    'NVDA@BINANCE': { ...binance, contract: 'NVDAUSDT', maxLeverage: 50, tiers: tiers([[50e3, 50, 0.01], [250e3, 25, 0.02], [1e6, 20, 0.025], [2e6, 15, 0.0333]]) },
    KO: { ...binance, contract: 'KOUSDT', maxLeverage: 20, tiers: tiers([[5e3, 20, 0.025], [10e3, 10, 0.05], [50e3, 5, 0.1], [100e3, 4, 0.125]]) } } }

  it('opens $400,000 at 20×: its fee, the whole value at the bracket’s leverage, maintenance without a fee', () => {
    const p = previewOrder(fx.flatPerpPortfolio, rules, { ...nvda, symbol: 'NVDA@BINANCE', notional: 400_000 })!
    expect(p.fee).toBeCloseTo(200, 6)
    expect(p.margin).toBeCloseTo(19_996.0008, 2)
    expect(p.ratioPct).toBeCloseTo((8_248.0004 / 99_720.016) * 100, 3)
    expect(p.liquidationPrice).toBeCloseTo(153.0819, 3)
    expect(feeText(fx.flatPerpPortfolio, p.feeRate)).toBe('0.05%')
  })

  it('a thin stock past $10,000 takes 5× as a whole, and the largest order still fits', () => {
    const at = (notional: number) => previewOrder(fx.flatPerpPortfolio, rules, { symbol: 'KO', side: 'buy', price: 100, leverage: 20, notional })!
    expect(at(30_006).margin).toBeCloseTo(6_000, 0)
    const most = maxOrder(fx.flatPerpPortfolio, rules, { symbol: 'KO', side: 'buy', price: 100, leverage: 20 })
    expect(at(most).fits).toBe(true)
    expect(at(most * 1.001).fits).toBe(false)
  })
})

describe('maxOrder', () => {
  it.each([
    ['opening', fx.flatPerpPortfolio, { ...nvda }],
    ['opening a short at 3×', fx.flatPerpPortfolio, { ...nvda, side: 'sell', leverage: 3 }],
    ['opening a stock the venue does not list', fx.flatPerpPortfolio, { ...nvda, symbol: 'PLTR', leverage: 5 }],
    ['opening bitcoin at 100×', fx.flatPerpPortfolio, { ...nvda, symbol: 'BTC', leverage: 100 }],
    ['adding', fx.perpPortfolio, { ...nvda, price: 201 }],
    ['flipping', fx.perpPortfolio, { ...nvda, side: 'sell' }],
  ] as const)('%s: the most that fits fits, and a dollar more does not', (_, account, o) => {
    const max = maxOrder(account, fx.perpRules, o)
    expect(max).toBeGreaterThan(200_000)
    expect(previewOrder(account, fx.perpRules, { ...o, notional: max - 1 })!.fits).toBe(true)
    expect(previewOrder(account, fx.perpRules, { ...o, notional: max + 1 })!.fits).toBe(false)
  })

  it('the margin tiers limit a large order more than the picked leverage does', () => {
    expect(maxOrder(fx.flatPerpPortfolio, fx.perpRules, nvda)).toBeCloseTo(798_084.72, 1) // not 20 × $100,000
    expect(maxOrder(fx.flatPerpPortfolio, fx.perpRules, { ...nvda, symbol: 'KIA' })).toBe(0)
    const broke = { ...fx.flatPerpPortfolio, perp: { ...fx.flatPerpPortfolio.perp!, marginEquity: 0 } }
    expect(maxOrder(broke, fx.perpRules, nvda)).toBe(0)
  })
})

it('a long pays a positive rate and a short receives it', () => {
  expect(fundingPerDay(100, 200, 0.01)).toBeCloseTo(-48, 9) // 20,000 × 0.0001 × 24
  expect(fundingPerDay(-100, 200, 0.01)).toBeCloseTo(48, 9)
  expect(Object.is(fundingPerDay(0, 200, 0.01), 0)).toBe(true)
})

it('names the fee the account pays', () => {
  expect(feeText(null)).toBe('0.1%')
  expect(feeText(fx.portfolio)).toBe('0.1%')
  expect(feeText(fx.perpPortfolio)).toBe('0.032%')
})

it('reads the funding an account pays: PopDEX’s, else the estimate behind it', async () => {
  const own = fx.derivatives({ symbol: 'NVDA', venue: 'PopDEX' })
  const other = fx.derivatives({ symbol: 'NVDA' })
  const read = vi.spyOn(api, 'derivatives').mockImplementation(async (_, venue) => ({ derivatives: venue ? own : other }))
  expect(await accountDerivatives('NVDA')).toBe(own)
  read.mockImplementation(async (_, venue) => ({ derivatives: venue ? null : other })) // no contract there
  expect(await accountDerivatives('PLTR')).toBe(other)
  read.mockImplementation(async (_, venue) => {
    if (venue) throw new Error('down')
    return { derivatives: other }
  })
  expect(await accountDerivatives('NVDA')).toBe(other)
  read.mockRestore()
})
