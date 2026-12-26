import { describe, expect, it } from 'vitest'
import { away, barDate, fmtPx, merge, type PracticePosition, type Round } from './practice'
import { quote } from './practiceQuote'

const round = (over: Partial<Round> = {}): Round => ({
  id: 'r1', status: 'open', version: 1, market: 'us', barSize: '1d', scaled: true, start: 0, bar: 0, bars: 30, first: 0, candles: [{ day: 0, o: 100, h: 101, l: 99, c: 100 }], startUsd: 10_000, riskRule: null,
  terms: { venue: 'PopDEX', asOf: '2026-12-24', maxLeverage: 20, feeRate: 0.00032, slippage: 0.0002, fundingPct: 0.01, minOrderUsd: 10,
    tiers: [{ upTo: 200_000, maxLeverage: 20, maintenanceRate: 0.03 }, { upTo: 1_000_000, maxLeverage: 10, maintenanceRate: 0.05 }] },
  account: { equity: 10_000, returnPct: 0, freeMargin: 10_000, worstPct: 0, fees: 0, funding: 0, liquidations: 0 },
  position: null, fills: [], reveal: null, result: null, createdAt: '2026-12-26T00:00:00Z', ...over,
})
const position: PracticePosition = { side: 'long', qty: 100, value: 10_000, entry: 100, leverage: 2, margin: 5000, pnl: 0, pnlPct: 0, stop: 90, target: null, liquidation: 3, riskPct: 10, openBar: 0 }

describe('quote', () => {
  // The same three orders as TestOrderSizes in api/internal/practice/engine_test.go.
  it.each([
    ['long', { leverage: 10, size: { by: 'risk', pct: 2 }, stop: 96, target: null }, 4876.74],
    ['short', { leverage: 20, size: { by: 'margin', pct: 100 }, stop: null, target: null }, 197_941.41],
    ['long', { leverage: 3, size: { by: 'margin', pct: 25 }, stop: null, target: null }, 7500],
  ] as const)('sizes a %s as the API does', (side, order, usd) => {
    const q = quote(round(), side, order)
    expect(q.problem).toBe('')
    expect(q.usd).toBeCloseTo(usd, 1)
  })

  it('names the loss at the stop and the liquidation price', () => {
    const q = quote(round(), 'long', { leverage: 10, size: { by: 'risk', pct: 2 }, stop: 96, target: 110 })
    expect(q.lossPct).toBeCloseTo(2, 6)
    expect(q.liquidation).toBeNull() // under $5,000 on $10,000: no price takes it
    const late = quote(round(), 'long', { leverage: 20, size: { by: 'margin', pct: 100 }, stop: 90, target: null })
    expect(late.liquidation!).toBeGreaterThan(90) // it is gone before the stop: no loss at the stop to name
    expect([late.late, late.lossPct, q.late]).toEqual([true, null, false])
    const full = quote(round(), 'long', { leverage: 20, size: { by: 'margin', pct: 100 }, stop: null, target: null })
    expect(full.lossPct).toBeNull()
    expect(full.liquidation).toBeGreaterThan(97)
    expect(full.liquidation).toBeLessThan(99)
  })

  it.each([
    [{ leverage: 5, size: { by: 'risk', pct: 1 }, stop: null, target: null }, 'needs a stop'],
    [{ leverage: 1, size: { by: 'risk', pct: 5 }, stop: 99.9, target: null }, 'needs more than 1×'],
    [{ leverage: 1, size: { by: 'margin', pct: 10 }, stop: 100, target: null }, 'stop must be below'],
    [{ leverage: 1, size: { by: 'margin', pct: 10 }, stop: null, target: 90 }, 'target must be above'],
    [{ leverage: 1, size: { by: 'margin', pct: 101 }, stop: null, target: null }, 'from 0 to 100%'],
    [{ leverage: 1, size: { by: 'margin', pct: NaN }, stop: null, target: null }, 'from 0 to 100%'],
    [{ leverage: 1, size: { by: 'margin', pct: 0.01 }, stop: null, target: null }, 'smallest order'],
  ] as const)('says why %o cannot be placed', (order, why) => {
    expect(quote(round(), 'long', order).problem).toContain(why)
  })

  it('adds at the leverage the position has, and not the other way', () => {
    const r = round({ position })
    const o = { leverage: 20, size: { by: 'margin', pct: 25 }, stop: 90, target: null } as const
    expect(quote(r, 'long', o)).toMatchObject({ problem: '', usd: 5000, margin: 2500 })
    expect(quote(r, 'short', o).problem).toContain('Close the position first')
  })
})

describe('merge', () => {
  const bar = (day: number) => ({ day, o: 1, h: 1, l: 1, c: 1 })
  it('adds the bars of a step, once', () => {
    const old = round({ candles: [bar(0), bar(1)] })
    const step = round({ version: 2, bar: 2, first: 2, candles: [bar(2)] })
    const now = merge(old, step)
    expect(now.candles.map((c) => c.day)).toEqual([0, 1, 2])
    expect(now.first).toBe(0)
    expect(merge(now, { ...step, version: 3 }).candles).toHaveLength(3) // an order's answer repeats the bar it was filled on
  })
  it('takes a whole round as it is', () => {
    expect(merge(round({ candles: [bar(0), bar(1)] }), round({ candles: [bar(0)] })).candles).toHaveLength(1)
  })
})

it('reads prices without a currency, levels in six figures and days as dates', () => {
  expect([fmtPx(1234.5), fmtPx(9.8765), fmtPx(0.000012345), fmtPx(null)]).toEqual(['1,234.50', '9.877', '0.00001235', '—'])
  expect([away(103.27, 5, -1), away(103.28, 5, 1)]).toEqual([98.1065, 108.444])
  expect(barDate('2014-02-27', 4)).toBe('2014-03-03')
})
