import { describe, expect, it } from 'vitest'
import type { Candle } from '../../../lib/types'
import { distance, FIB_ORDER, fibLevels, hit, indexOfTime, measure, placeChips, priceAtDrag, roomFor, snapPrice, spanText, timeOfIndex, type Shape } from './geometry'

const bar = (t: number, c = 100): Candle => ({ t, o: c, h: c + 2, l: c - 2, c, v: 1 })
const HOUR = 3600
// A stock's hourly bars: two days of three, with a night between.
const stock = [0, 1, 2, 24, 25, 26].map((h) => bar(1_000_000_800 + h * HOUR))

describe('times on the bars', () => {
  it('finds the bar that holds a time, across the gap of a night', () => {
    const t0 = stock[0].t
    expect(stock.map((b) => indexOfTime(stock, b.t))).toEqual([0, 1, 2, 3, 4, 5])
    expect(indexOfTime(stock, t0 + 30 * 60)).toBe(0)
    expect(indexOfTime(stock, t0 + 10 * HOUR)).toBe(2) // the night belongs to the day's last bar
    expect(indexOfTime([], t0)).toBeNaN()
  })
  it('puts a point past either end back on the same bar it was drawn at', () => {
    for (let i = -30; i < 40; i++) expect(indexOfTime(stock, timeOfIndex(stock, i))).toBe(i)
  })
  it('keeps a point drawn before the history on its own bar once that is loaded', () => {
    const older = Array.from({ length: 50 }, (_, i) => bar(stock[0].t - (50 - i) * HOUR))
    const all = [...older, ...stock]
    expect(indexOfTime(all, older[7].t)).toBe(7)
    expect(indexOfTime(stock, older[7].t)).toBeLessThan(0)
  })
  it('uses the interval when there is a single bar', () => {
    expect(indexOfTime([bar(HOUR * 10)], HOUR * 13, HOUR)).toBe(3)
    expect(timeOfIndex([bar(HOUR * 10)], 3, HOUR)).toBe(HOUR * 13)
  })
})

describe('dragging a line to a price', () => {
  const priceAt = (y: number) => 200 - y / 2 // a 400 px pane from 200 down to 0
  const cents = (p: number) => Math.round(p * 100) / 100
  it('keeps the finger the same distance from the line it took hold of', () => {
    expect(priceAtDrag(priceAt, 100, 0, 400, cents)).toBe(150)
    expect(priceAtDrag(priceAt, 112, 12, 400, cents)).toBe(150)
  })
  it('stays inside the pane and never gives a price of zero or less', () => {
    expect(priceAtDrag(priceAt, -80, 0, 400, cents)).toBe(200)
    expect(priceAtDrag(priceAt, 900, 0, 390, cents)).toBe(5)
    expect(priceAtDrag(priceAt, 900, 0, 400, cents)).toBeNull()
    expect(priceAtDrag(() => null, 10, 0, 400, cents)).toBeNull()
  })
  it('rounds to what the price is quoted in', () => expect(priceAtDrag(priceAt, 33.337, 0, 400, cents)).toBe(183.33))
})

describe('labels', () => {
  it('pushes two on the same price apart and leaves their lines where they are', () => {
    const { placed, more } = placeChips([{ id: 'stop', y: 100, rank: 0 }, { id: 'alert', y: 103, rank: 5 }], 24, 20, 300)
    expect(more).toBe(0)
    expect(placed[1].y - placed[0].y).toBeGreaterThanOrEqual(24)
    expect(placed.map((p) => p.at)).toEqual([100, 103])
  })
  it('holds a level outside the pane at its edge, saying which way', () => {
    const { placed } = placeChips([{ id: 'far', y: -400, rank: 1 }, { id: 'low', y: 900, rank: 1 }], 24, 20, 300)
    expect(placed.map((p) => [p.id, p.off])).toEqual([['far', 'up'], ['low', 'down']])
    for (const p of placed) expect(p.y >= 20 && p.y <= 300).toBe(true)
  })
  it('keeps labels held at an edge in the order of their prices', () => {
    const { placed } = placeChips([{ id: 'target', y: 10, rank: 1 }, { id: 'sell', y: -30, rank: 5 }, { id: 'alert', y: -20, rank: 6 }], 24, 50, 300)
    expect(placed.toSorted((a, b) => a.y - b.y).map((p) => p.id)).toEqual(['sell', 'alert', 'target'])
  })
  it('gives the room to the stop before the alerts, and counts the rest', () => {
    const many = Array.from({ length: 30 }, (_, i) => ({ id: `a${i}`, y: i * 10, rank: 6 }))
    const { placed, more } = placeChips([...many, { id: 'stop', y: 150, rank: 0 }], 24, 0, 240)
    expect(placed).toHaveLength(10)
    expect(more).toBe(21)
    expect(placed.some((p) => p.id === 'stop')).toBe(true)
    placed.reduce((a, b) => (expect(b.y - a.y).toBeGreaterThanOrEqual(23.99), b))
  })
})

describe('drawings', () => {
  it('takes a bar\'s high when the tap is near it, else the tap', () => {
    expect(snapPrice(bar(1, 100), 101.7, 0.5)).toBe(102)
    expect(snapPrice(bar(1, 100), 101.1, 0.5)).toBe(101.1)
    expect(snapPrice(undefined, 101.7, 0.5)).toBe(101.7)
  })
  it('retraces from where the move ended', () => {
    const up = fibLevels(100, 200)
    expect(up[0]).toEqual({ r: 0, price: 200 })
    expect(up.find((l) => l.r === 0.618)!.price).toBeCloseTo(138.2)
    expect(fibLevels(200, 100).find((l) => l.r === 0.382)!.price).toBeCloseTo(138.2)
  })
  it('labels only the levels with room, the ends first', () => {
    expect([...roomFor([0, 24, 38, 50, 62, 79, 100], 12, FIB_ORDER)].sort()).toEqual([0, 1, 2, 3, 4, 5, 6])
    expect([...roomFor([0, 5, 8, 10, 12, 16, 20], 14, FIB_ORDER)].sort()).toEqual([0, 6])
    expect([...roomFor([0, 7, 11, 15, 19, 24, 30], 14, FIB_ORDER)].sort()).toEqual([0, 3, 6])
    expect(roomFor([Number.NaN, 5], 14, [0, 1])).toEqual(new Set([1]))
  })
  it('measures a move and what it is of the margin', () => {
    const r = measure(100, 95.8, 12, 20, 'long')
    expect(r.pct).toBeCloseTo(-4.2)
    expect(r.marginPct).toBeCloseTo(-84)
    expect(measure(100, 95.8, 12, 20, 'short').marginPct).toBeCloseTo(84)
  })
  it('says how long it took', () => {
    expect([900, 12 * HOUR, 76 * HOUR, 20 * 86_400].map(spanText)).toEqual(['15 min', '12 h', '3 d 4 h', '20 d'])
  })
  const p = (x: number, y: number) => ({ x, y })
  const shapes: Shape[] = [
    { kind: 'hline', points: [p(50, 100)] },
    { kind: 'trend', points: [p(0, 200), p(100, 300)] },
    { kind: 'zone', points: [p(200, 150), p(300, 250)] },
    { kind: 'text', points: [p(10, 380)], box: { w: 80, h: 20 } },
    { kind: 'fib', points: [p(150, 320), p(180, 360)], rows: [320, 340, 360] },
  ]
  it('is hit on its lines only, so the inside of a zone can still be tapped', () => {
    expect(hit(p(390, 104), shapes, 400, 6)).toBe(0)
    expect(hit(p(52, 250), shapes, 400, 6)).toBe(1)
    expect(hit(p(200, 200), shapes, 400, 6)).toBe(2)
    expect(hit(p(250, 200), shapes, 400, 6)).toBe(-1)
    expect(hit(p(40, 370), shapes, 400, 6)).toBe(3)
    expect(hit(p(390, 341), shapes, 400, 6)).toBe(4) // its lines run to the right edge
    expect(hit(p(100, 341), shapes, 400, 6)).toBe(-1)
  })
  it('is never hit where the chart has no place for it', () => expect(distance(p(1, 1), { kind: 'trend', points: [p(NaN, 1), p(2, 2)] }, 400)).toBe(Infinity))
})
