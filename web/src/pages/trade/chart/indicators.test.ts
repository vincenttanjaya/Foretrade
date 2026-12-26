import { describe, expect, it } from 'vitest'
import type { Candle } from '../../../lib/types'
import cases from './indicator-cases.json'
import { atr, bollinger, closesAt, ema, macd, rsi, sma, vwap } from './indicators'

const bars = cases.bars as Candle[]
const closes = bars.map((b) => b.c)

/** The table is written and checked by the Go indicators (api/internal/chartnotes/indicators_test.go). */
describe('indicators give the numbers the Go ones give', () => {
  const b = bollinger(closes, 20, 2)
  const m = macd(closes, 12, 26, 9)
  const got: Record<string, number[]> = {
    sma5: sma(closes, 5), ema10: ema(closes, 10), rsi14: rsi(closes, 14), atr14: atr(bars, 14),
    bollUpper: b.upper, bollMid: b.mid, bollLower: b.lower, macd: m.macd, macdSignal: m.signal,
  }
  it('covers every column of the table', () => expect(Object.keys(got).sort()).toEqual(Object.keys(cases.want).sort()))
  it.each(Object.keys(cases.want))('%s', (key) => {
    const want = (cases.want as Record<string, (number | null)[]>)[key]
    expect(got[key]).toHaveLength(want.length)
    want.forEach((w, i) => (w == null ? expect(got[key][i]).toBeNaN() : expect(got[key][i]).toBeCloseTo(w, 6)))
  })
})

describe('indicators on odd input', () => {
  it('have no value on fewer bars than they need', () => {
    for (const out of [sma([1, 2], 3), ema([1, 2], 3), rsi([1, 2, 3], 3), atr(bars.slice(0, 3), 3), bollinger([1], 2, 2).upper, macd(closes.slice(0, 20), 12, 26, 9).signal])
      expect(out.every(Number.isNaN)).toBe(true)
    expect(sma([], 3)).toEqual([])
  })
  it('RSI is 50 when nothing moved and 100 when nothing fell', () => {
    expect(rsi([5, 5, 5, 5], 3)[3]).toBe(50)
    expect(rsi([1, 2, 3, 4], 3)[3]).toBe(100)
  })
})

describe('VWAP', () => {
  const day = 86_400 * 20_000
  const at = (t: number, p: number, v: number): Candle => ({ t, o: p, h: p, l: p, c: p, v })
  it('weighs prices by volume and starts again each UTC day', () => {
    expect(vwap([at(day, 100, 1), at(day + 3600, 200, 3), at(day + 86_400, 50, 2)])).toEqual([100, 175, 50])
  })
  it('has no value before a session trades', () => {
    const [a, b] = vwap([at(day, 100, 0), at(day + 3600, 120, 2)])
    expect(a).toBeNaN()
    expect(b).toBe(120)
  })
})

it('a compared symbol keeps its last close through the hours it does not trade', () => {
  const own = [1, 2, 3, 4].map((t) => ({ ...bars[0], t }))
  const other = [{ ...bars[0], t: 2, c: 10 }, { ...bars[0], t: 4, c: 11 }]
  expect(closesAt(own, other)).toEqual([NaN, 10, 10, 11])
})
