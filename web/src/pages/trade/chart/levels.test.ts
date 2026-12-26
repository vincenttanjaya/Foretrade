import { describe, expect, it } from 'vitest'
import type { Alert, Plan, Position } from '../../../lib/types'
import { buildLevels, effectOf, question, rankOf, type Holdings, type Level, type TicketDraft } from './levels'
import { DEFAULTS, lengthOf, readPrefs } from './prefs'

const position = (over: Partial<Position> = {}): Position => ({
  symbol: 'NVDA', qty: 10, avgPrice: 180, markPrice: 185, marketValue: 1850, unrealizedPnl: 50, unrealizedPnlPct: 2.7, stopLoss: 170, takeProfit: 210, ...over,
})
const draft = (over: Partial<TicketDraft> = {}): TicketDraft => ({ side: 'buy', entry: null, stop: null, take: null, notional: 0, leverage: 1, liquidation: null, ...over })
const alert = (over: Partial<Alert> = {}) => ({ id: 'a1', symbol: 'NVDA', trigger: 'price', op: 'above', price: 200, action: 'notify', notional: null, status: 'active', currency: null, ...over }) as Alert
const held = (over: Partial<Holdings> = {}): Holdings => ({ symbol: 'NVDA', price: 185, position: position(), leverage: 1, alerts: [], ticket: null, plan: null, ...over })
const ids = (h: Holdings) => buildLevels(h).filter((l) => Number.isFinite(l.price)).map((l) => l.id)
const plan = { symbol: 'NVDA', direction: 'long', entry: 184, stopLoss: 176, takeProfit: 200 } as Plan

describe('levels on the chart', () => {
  it('lists what the position, the ticket and the alerts have', () => {
    const h = held({ position: position({ perp: { leverage: 10, liquidationPrice: 163 } as Position['perp'] }), alerts: [alert(), alert({ id: 'o1', action: 'buy', op: 'below', price: 175, notional: 500 })] })
    expect(ids(h)).toEqual(['avg', 'liq', 'stop', 'target', 'alert:a1', 'alert:o1'])
    expect(buildLevels(h).at(-1)).toMatchObject({ kind: 'order', title: 'Buy $500', color: '--up' })
  })
  it('keeps an unset stop in the list, without a price', () => {
    const stop = buildLevels(held({ position: position({ stopLoss: null }) })).find((l) => l.id === 'stop')!
    expect(stop.price).toBeNaN()
    expect(stop.drag).toBe(true)
  })
  it("draws a plan's stop once when the ticket took it over", () => {
    expect(ids(held({ position: undefined, plan }))).toEqual(['plan-entry', 'plan-stop', 'plan-target'])
    expect(ids(held({ position: undefined, plan, ticket: draft({ stop: 176, take: 205 }) }))).toEqual(['plan-entry', 'plan-target', 'ticket-stop', 'ticket-target'])
  })
  it("reads an alert set in the listing's currency in USD, and leaves out one it can't convert", () => {
    const yen = alert({ currency: 'JPY', price: 30_000 })
    expect(buildLevels(held({ position: undefined, alerts: [yen], local: { currency: 'JPY', fx: 0.0065 } }))[0].price).toBeCloseTo(195)
    expect(ids(held({ position: undefined, alerts: [yen], local: null }))).toEqual([])
  })
  it('gives the stop its label before an alert', () => {
    const [stop, a] = [{ kind: 'stop', price: 100 }, { kind: 'alert', price: 185 }] as Level[]
    expect(rankOf(stop, 185)).toBeLessThan(rankOf(a, 185))
  })
})

describe('what a level does', () => {
  const stop = { kind: 'stop' } as const
  it("a long's stop: the money from the average price, and its share of the margin", () => {
    expect(effectOf(stop, 171.2, held({ leverage: 10 }))).toMatchObject({ short: '−$88.00', long: 'risk $88.00 (49% of its margin)' })
    expect(effectOf(stop, 171.2, held({ leverage: 10 })).pct).toBeCloseTo(-7.459, 2)
    expect(effectOf(stop, 171.2, held()).long).toBe('risk $88.00') // at 1× the share says nothing new
  })
  it('a stop past the entry locks a gain in', () => expect(effectOf(stop, 183, held())).toMatchObject({ short: '+$30.00', long: 'locks in $30.00' }))
  it('mirrors for a short', () => {
    const short = held({ position: position({ qty: -10 }) })
    expect(effectOf(stop, 195, short)).toMatchObject({ short: '−$150', long: 'risk $150' })
    expect(effectOf(stop, 180, short).problem).toBe('For a short, the stop must be above the price ($185.00).')
    expect(effectOf({ kind: 'target' }, 150, short).short).toBe('+$300')
    expect(effectOf({ kind: 'target' }, 150, short).problem).toBeUndefined()
  })
  it('refuses a stop on the wrong side of the price, and one at it', () => {
    expect(effectOf(stop, 190, held()).problem).toContain('below the price')
    expect(effectOf(stop, 185, held()).problem).toBeDefined()
    expect(effectOf({ kind: 'target' }, 184, held()).problem).toContain('above the price')
  })
  it('warns that a stop past the liquidation price never fills', () => {
    const h = held({ leverage: 10, position: position({ perp: { leverage: 10, liquidationPrice: 163 } as Position['perp'] }) })
    expect(effectOf(stop, 160, h).warning).toContain('$163.00')
    expect(effectOf(stop, 164, h).warning).toBeUndefined()
  })
  it("measures a limit order's stop from its trigger", () => {
    const h = held({ position: undefined, ticket: draft({ entry: 150, notional: 1500, stop: 140 }) })
    expect(effectOf({ kind: 'ticket-stop' }, 140, h).long).toBe('risk $100')
    expect(effectOf({ kind: 'ticket-stop' }, 140, h).problem).toBeUndefined()
    expect(effectOf({ kind: 'ticket-stop' }, 155, h).problem).toContain('below the entry ($150.00)')
  })
  it('asks for an amount before it names money', () => {
    expect(effectOf({ kind: 'ticket-stop' }, 170, held({ position: undefined, ticket: draft({ stop: 170 }) }))).toMatchObject({ short: '', long: 'Type an amount to see the money at risk.' })
  })
  it('lets an alert cross the price, but not a limit order', () => {
    expect(effectOf({ kind: 'alert', alert: alert() }, 150, held()).problem).toBeUndefined()
    expect(effectOf({ kind: 'order', alert: alert({ action: 'buy', op: 'below' }) }, 190, held()).problem).toContain('already below')
  })
  it('asks once, in one sentence', () => {
    const l = buildLevels(held()).find((x) => x.id === 'stop')!
    expect(question(l, '$146.00', effectOf(l, 146, held({ leverage: 10 })))).toBe('Move stop to $146.00, risk $340?')
    const a = buildLevels(held({ alerts: [alert()] })).at(-1)!
    expect(question(a, '$182.40', effectOf(a, 182.4, held()))).toBe('Move the alert to $182.40?')
  })
})

describe('chart settings kept on the device', () => {
  it('reads what is right in a damaged copy and falls back for the rest', () => {
    expect(readPrefs(null)).toEqual(DEFAULTS)
    expect(readPrefs('{oops')).toEqual(DEFAULTS)
    expect(readPrefs('null')).toEqual(DEFAULTS)
    const p = readPrefs(JSON.stringify({ averages: [{ on: true, type: 'EMA', length: 9 }, { length: -4 }], rsi: { on: true, length: 'x' }, hidden: [1, 'NVDA:liq'], bollinger: { width: 90 } }))
    expect(p.averages).toEqual([{ on: true, type: 'EMA', length: 9 }, DEFAULTS.averages[1]])
    expect(p.rsi).toEqual({ on: true, length: 14 })
    expect(p.hidden).toEqual(['NVDA:liq'])
    expect(p.bollinger.width).toBe(2)
  })
  it('takes whole numbers of bars only', () => expect(['20', '1', '400', '0', '401', '2.5', '', 'abc'].map(lengthOf)).toEqual([20, 1, 400, null, null, null, null, null]))
})
