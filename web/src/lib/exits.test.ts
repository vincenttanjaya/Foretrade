import { describe, expect, it } from 'vitest'
import { draftOf, ladderOf, NO_EXITS, planLevels, planText, pnlAt, readExits, rungsOf, type ExitContext, type ExitDraft, type PositionExits } from './exits'
import type { Position } from './types'

const long: ExitContext = { dir: 1, price: 100, entry: 100, stop: 95, qty: 10, feeRate: 0.001 }
const draft = (d: Partial<ExitDraft>): ExitDraft => ({ ...NO_EXITS, ...d })
const rows = (...r: [string, string][]) => r.map(([at, share]) => ({ at, share }))

describe('readExits', () => {
  it('has nothing to send and nothing to fix while nothing is set', () => {
    expect(readExits(NO_EXITS, long)).toMatchObject({ plan: undefined, error: undefined })
  })

  it('sends prices or R as typed, and estimates each target after the fee', () => {
    const r = readExits(draft({ unit: 'r', rows: rows(['1', '50'], ['3', '25']), breakEven: true }), long)
    expect(r.plan).toEqual({ targets: [{ r: 1, sharePct: 50 }, { r: 3, sharePct: 25 }], breakEven: true })
    expect(r.rows.map((x) => x.price)).toEqual([105, 115])
    expect(r.rows[0].pnl).toBeCloseTo(5 * (104.979 - 100) - 5 * 104.979 * 0.001, 9) // sold 2 bps under 105, less the fee
    expect(r.rest).toBe(25)
  })

  it('mirrors every sign for a short', () => {
    const short: ExitContext = { ...long, dir: -1, stop: 104 }
    const r = readExits(draft({ unit: 'r', rows: rows(['2', '100']) }), short)
    expect(r.rows[0].price).toBe(92)
    expect(r.rows[0].pnl).toBeCloseTo(10 * (100 - 92.0184) - 10 * 92.0184 * 0.001, 9)
    expect(readExits(draft({ rows: rows(['101', '50']) }), short).error).toBe('Set this below $100.00.')
  })

  it.each<[string, Partial<ExitDraft>, string]>([
    ['a target behind the price', { rows: rows(['99', '50']) }, 'Set this above $100.00.'],
    ['no price', { rows: rows(['', '50']) }, 'Enter a price.'],
    ['words for a price', { rows: rows(['abc', '50']) }, 'Enter a price.'],
    ['no share', { rows: rows(['110', '']) }, 'Enter a share from 1 to 100%.'],
    ['a share over 100', { rows: rows(['110', '101']) }, 'Enter a share from 1 to 100%.'],
    ['shares over 100 together', { rows: rows(['110', '60'], ['120', '60']) }, 'The targets add up to 120%. Keep them at 100% or less.'],
    ['one price twice', { rows: rows(['110', '10'], ['110', '10']) }, 'Another target has this price.'],
    ['a trail too wide', { trail: 'pct', by: '60' }, 'Trail by 0.1% to 50%.'],
    ['a trail of nothing', { trail: 'atr', by: '' }, 'Trail by 0.1 to 10 times the ATR.'],
    ['a trail that starts below zero', { trail: 'pct', by: '5', arm: '-1' }, 'Start the trail after 0% to 500% of profit.'],
  ])('refuses %s', (_, d, error) => {
    expect(readExits(draft(d), long)).toMatchObject({ error, plan: undefined })
  })

  it('needs a stop on the losing side to count in R', () => {
    for (const stop of [null, 100, 104]) expect(readExits(draft({ unit: 'r', rows: rows(['1', '50']) }), { ...long, stop }).error).toBe('R needs a stop on the losing side of your entry.')
  })

  it('sends a trail with only what it uses', () => {
    expect(readExits(draft({ trail: 'pct', by: '5' }), long).plan).toEqual({ trail: { pct: 5 } })
    expect(readExits(draft({ trail: 'atr', by: '2.5', interval: '4h', arm: '3' }), long).plan).toEqual({ trail: { atr: 2.5, interval: '4h', armPct: 3 } })
  })
})

const exits: PositionExits = {
  targets: [
    { n: 1, price: 110, sharePct: 40, qty: 4, pnl: 39.5, filledAt: '2026-10-01T10:00:00Z', fillPrice: 110.5 },
    { n: 2, price: 120, sharePct: 30, qty: 3, pnl: 59.6, filledAt: null, fillPrice: null },
  ],
  breakEven: { price: 100.24, done: true },
  trail: { pct: 5, atr: 0, interval: '', distance: 5, armPct: 15, armPrice: 115, best: null, armed: false },
  stopKind: 'break_even',
}
const position = (p: Partial<Position> = {}): Position => ({
  symbol: 'SOL', qty: 6, avgPrice: 100, markPrice: 112, marketValue: 672, unrealizedPnl: 72, unrealizedPnlPct: 12, stopLoss: 100.24, takeProfit: null, exits, ...p,
})

describe('a position with exits', () => {
  it('opens in the form with the targets still to come, as shares of what is left', () => {
    expect(draftOf(exits)).toEqual({ unit: 'price', rows: [{ at: '120', share: '50' }], breakEven: false, trail: 'pct', by: '5', interval: '1d', arm: '15' })
    expect(draftOf(undefined)).toBe(NO_EXITS)
  })

  it('keeps shares that add up to everything adding up to everything', () => {
    const t = (sharePct: number, filled = false) => ({ ...exits.targets[1], sharePct, filledAt: filled ? '2026-10-01T10:00:00Z' : null })
    for (const shares of [[33.3, 33.3, 33.4], [14, 28.7, 28.7, 28.6], [7, 31, 31, 31]]) {
      const d = draftOf({ ...exits, targets: shares.map((s, i) => t(s, i === 0)) })
      expect(d.rows.reduce((a, r) => a + Number(r.share), 0)).toBeCloseTo(100, 9)
    }
  })

  it('reads as a ladder from the stop up', () => {
    const r = rungsOf(position(), 0.001)
    expect(r.map((x) => [x.label, x.price, x.detail])).toEqual([
      ['Break-even stop', 100.24, 'closes what is left · 5% trail starts at $115.00'],
      ['Target 1', 110.5, 'filled · 4 SOL'],
      ['Target 2', 120, 'closes 50% · 3 SOL'],
    ])
    expect(r[0].pnl).toBeCloseTo(pnlAt(1, 6, 100, 100.24, 0.001), 9)
    expect(r[1]).toMatchObject({ filled: true, pnl: 39.5 })
    expect(rungsOf(position({ exits: undefined }), 0.001)).toEqual([])
  })

  it('gives the single target what the ladder leaves in front of it', () => {
    const take = (takeProfit: number) => rungsOf(position({ takeProfit }), 0.001).at(-1)
    expect(take(130)).toMatchObject({ label: 'Take profit', detail: 'closes what is left' })
    expect(take(130)!.pnl).toBeCloseTo(pnlAt(1, 3, 100, 130, 0.001), 9)
    expect(take(115)).toMatchObject({ detail: 'closes everything' }) // before target 2
  })

  it('says a stop is not there yet when only the first target will set it', () => {
    const waiting = { ...exits, trail: null, breakEven: { price: 100.24, done: false }, stopKind: '' as const, targets: [exits.targets[1]] }
    expect(rungsOf(position({ exits: waiting, stopLoss: null }), 0.001)[0]).toMatchObject({ detail: 'set after target 1; no stop until then', pnl: null })
  })
})

it('starts a ladder from the risk when there is a stop, else from the price', () => {
  expect(ladderOf(NO_EXITS, long)).toMatchObject({ unit: 'r', breakEven: true, rows: [{ at: '1', share: '33.3' }, { at: '2', share: '33.3' }, { at: '3', share: '33.4' }] })
  expect(ladderOf(NO_EXITS, { ...long, dir: -1, stop: null }).rows.map((r) => r.at)).toEqual(['95', '90', '80'])
  for (const c of [long, { ...long, stop: null }]) expect(readExits(ladderOf(NO_EXITS, c), c).error).toBeUndefined()
})

it('says a plan in a few words', () => {
  expect(planText(undefined)).toBe('')
  expect(planText({ targets: [{ r: 1, sharePct: 50 }], breakEven: true, trail: { atr: 2, interval: '4h' } })).toBe('1 target · break-even after the first · 2 × ATR trail (4h)')
})

describe('planLevels', () => {
  const levels = (d: ExitDraft, c: ExitContext) => planLevels(readExits(d, c), c)

  it('aims at the average target, each by its share', () => {
    expect(levels(draft({ unit: 'r', rows: rows(['1', '50'], ['3', '25']) }), long)).toEqual({ stop: 95, take: (105 * 50 + 115 * 25) / 75 })
    expect(levels(NO_EXITS, long)).toEqual({ stop: 95, take: null })
  })

  it('takes a percent trail that starts at once as the stop, where it is the tighter one', () => {
    const trail = (by: string, arm = '') => draft({ trail: 'pct', by, arm })
    expect(levels(trail('10'), { ...long, stop: null }).stop).toBeCloseTo(90, 9)
    expect(levels(trail('10'), long).stop).toBe(95)
    expect(levels(trail('2'), long).stop).toBeCloseTo(98, 9)
    expect(levels(trail('2'), { ...long, dir: -1, stop: 104 }).stop).toBeCloseTo(102, 9)
    expect(levels(trail('2', '5'), { ...long, stop: null }).stop).toBeNull() // not until it is 5% ahead
  })
})
