import { describe, expect, it } from 'vitest'
import { BLANK, fmtShare, fmtTimes, holdPath, readQuery, readTicket, ticketPath, writeQuery, type HoldOption, type HoldPlan } from './hold'

const read = (s: string) => readQuery(new URLSearchParams(s))

describe('the planner’s link', () => {
  it('carries every input both ways and leaves the defaults out', () => {
    const q = { ...BLANK, symbol: 'ADBE', side: 'short' as const, days: 90, money: 2500, leverage: 10, times: 4, mode: 'cross' as const, target: 150.5, wrong: 260, steps: 6, down: 30 }
    expect(read(writeQuery(q))).toEqual(q)
    expect(writeQuery({ ...BLANK, symbol: 'ADBE' })).toBe('?symbol=ADBE')
    expect(holdPath({ symbol: 'brk', leverage: 3 })).toBe('/hold?symbol=brk&lev=3')
  })

  it('opens an old or edited link on the defaults, never on a number the API refuses', () => {
    expect(read('symbol= adbe &days=0&money=-5&lev=900&times=x&mode=hedge&side=up&target=NaN&wrong=-1&steps=99&down=2')).toEqual({ ...BLANK, symbol: 'ADBE' })
    expect(read('lev=5&times=5').times).toBeNull() // all the setting carries
    expect(read('lev=5&times=12').times).toBeNull()
  })
})

it('says none and all only when they are', () => {
  expect([0, 0.4, 1, 93.3, 99.7, 100].map(fmtShare)).toEqual(['0%', '<1%', '1%', '93%', '>99%', '100%'])
  expect([2.58, 20, 1.04].map(fmtTimes)).toEqual(['2.6×', '20×', '1×'])
})

describe('the ticket link', () => {
  const plan = { symbol: 'NVDA', side: 'long', target: 260, terms: { maxLeverage: 20 } } as HoldPlan
  const option = { notional: 20_000.009, leverage: 25, stop: null, liquidation: 176.4, levels: [] as HoldOption['levels'] } as HoldOption
  const open = (path: string) => readTicket(new URL(path, 'http://x').searchParams)

  it('takes the plan’s stop, else its liquidation price, and never more leverage than the contract has', () => {
    expect(open(ticketPath(plan, option))).toEqual({ side: 'buy', notional: 20_000, leverage: 20, stop: 176.4, take: 260, limit: null })
    expect(open(ticketPath({ ...plan, side: 'short', target: null }, { ...option, stop: 190 }))).toMatchObject({ side: 'sell', stop: 190, take: null })
  })

  it('opens a staged plan on its first step and the later ones as limit orders', () => {
    const staged = { ...option, levels: [{ price: 180, usd: 500 }, { price: 170, usd: 500 }] }
    expect(open(ticketPath(plan, staged))).toMatchObject({ notional: 500, limit: null })
    expect(open(ticketPath(plan, staged, 1))).toMatchObject({ notional: 500, limit: 170 })
  })

  it('is not read from any other link', () => {
    expect(open('/trade/NVDA?side=buy')).toBeNull()
    expect(open('/trade/NVDA?from=hold&size=-4')).toBeNull()
  })
})
