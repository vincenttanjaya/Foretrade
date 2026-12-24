import { describe, expect, it } from 'vitest'
import * as fx from '../test/fixtures'
import { feeText, fundingPerDay, maxOrder, previewOrder } from './perp'

const nvda = { symbol: 'NVDA', side: 'buy', price: 200, leverage: 20 } as const

// The numbers are the ones worked by hand in api/internal/paper/perp_test.go (TestPerpMarginByHand).
describe('previewOrder', () => {
  it('opens $1,000,000 of NVDA at 20× on $100,000', () => {
    const p = previewOrder(fx.flatPerpPortfolio, fx.perpRules, { ...nvda, notional: 1_000_000 })!
    expect(p.qty).toBeCloseTo(4999.0002, 4)
    expect(p.fee).toBeCloseTo(320, 6)
    expect(p.margin).toBeCloseTo(49_990.002, 2)
    expect(p.ratioPct).toBeCloseTo(25.1256, 3)
    expect(p.liquidationPrice).toBeCloseTo(184.718, 3)
    expect(p.fits).toBe(true)
  })

  it('shares the margin with a second, short position', () => {
    const p = previewOrder(fx.perpPortfolio, fx.perpRules, { symbol: 'AAPL', side: 'sell', price: 332, leverage: 10, notional: 300_000 })!
    expect(p.qty).toBeCloseTo(-903.7954, 3)
    expect(p.margin).toBeCloseTo(30_006.0012, 2)
    expect(p.ratioPct).toBeCloseTo((39_998.0016 / 99_324.028) * 100, 3)
    expect(p.liquidationPrice).toBeCloseTo(394.5152, 3)
  })

  it('a close frees the margin, pays the fee and leaves nothing to liquidate', () => {
    const p = previewOrder(fx.perpPortfolio, fx.perpRules, { ...nvda, side: 'sell', notional: 4999.0002 * 199.96 })!
    expect(p).toMatchObject({ qty: 0, ratioPct: null, liquidationPrice: null, fits: true })
    expect(p.margin).toBeCloseTo(-49_990.002, 2)
  })

  it('a reducing order keeps the leverage of the position, and is allowed whatever the margin', () => {
    const p = previewOrder(fx.perpPortfolio, fx.perpRules, { ...nvda, side: 'sell', leverage: 1, notional: 199_960 })!
    expect(p.qty).toBeCloseTo(3999.0002, 4)
    expect(p.margin).toBeCloseTo(-10_000, 4) // $200,000 at the position's 20×, not at the 1× picked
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

describe('maxOrder', () => {
  it.each([
    ['opening', fx.flatPerpPortfolio, { ...nvda }],
    ['opening a short at 3×', fx.flatPerpPortfolio, { ...nvda, side: 'sell', leverage: 3 }],
    ['adding', fx.perpPortfolio, { ...nvda, price: 201 }],
    ['flipping', fx.perpPortfolio, { ...nvda, side: 'sell' }],
  ] as const)('%s: the most that fits fits, and a dollar more does not', (_, account, o) => {
    const max = maxOrder(account, fx.perpRules, o)
    expect(max).toBeGreaterThan(200_000)
    expect(previewOrder(account, fx.perpRules, { ...o, notional: max - 1 })!.fits).toBe(true)
    expect(previewOrder(account, fx.perpRules, { ...o, notional: max + 1 })!.fits).toBe(false)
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
