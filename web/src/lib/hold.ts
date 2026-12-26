// The holding planner's client (contract "Holding planner"): GET /api/hold/survival and /api/hold/plan.
import { get, qs } from './api'

export type HoldSide = 'long' | 'short'
export type HoldMode = 'isolated' | 'cross'

export type HoldRung = {
  leverage: number
  liquidatedPct: number
  lowPct: number // 95% range for the group's `separate` holds
  highPct: number
  wonLaterPct: number | null // of the liquidated, the share that would have ended in profit
}
export type HoldGroup = {
  n: number
  separate: number // starts at least the holding time apart
  thin: boolean // fewer than 10 of them
  rungs: HoldRung[]
  needs: { survivedPct: number; collateralPct: number; leverage: number }[]
  worst: string // the date of the worst start, '' without one
}
export type HoldSurvival = {
  symbol: string
  name: string
  side: HoldSide
  days: number
  tradable: boolean
  price: number
  priceLive: boolean
  downNowPct: number
  downPct: number
  all: HoldGroup
  down: HoldGroup
  basis: 'all' | 'down'
  history: { source: string; currency: string; from: string; to: string; sessions: number; nights: boolean; high52w: number }
  terms: {
    venue: string
    contract: string
    asOf: string
    maxLeverage: number
    feeRate: number
    liquidationRate: number
    tiers: { upTo: number; maxLeverage: number; maintenanceRate: number }[]
    baseFunding: number
    fundingCap: number
  }
  termsListed: boolean
  funding: { source: string; nowPct: number; avgPct: number; highPct: number; hours: number; assumed: boolean }
  notes: string[]
}
export type HoldOutcome = {
  days: number
  n: number
  separate: number
  survivedPct: number
  lowPct: number
  highPct: number
  stoppedPct: number
  wonPct: number
  medianUsd: number
  worstUsd: number
  medianLossUsd: number
}
export type HoldOption = {
  key: 'all_in' | 'yours' | 'lower' | 'staged' | 'stop' | 'one'
  notional: number
  money: number
  effective: number
  leverage: number
  liquidation: number | null
  liquidatedEnd: number | null
  stop: number | null
  stopLossUsd: number | null
  levels: { price: number; usd: number }[]
  costUsd: number
  costPct: number
  atTarget: number | null
  twiceAsLong: number | null
  atTargetFull: number | null
  twiceAsLongFull: number | null
  past: HoldOutcome
  pastTwice: HoldOutcome | null
}
export type HoldPlan = HoldSurvival & {
  answer: string[]
  setup: {
    exposure: number
    leverage: number
    mode: HoldMode
    money: number
    behind: number
    effective: number
    spare: number
    now: HoldRung
    more: { extra: number; effective: number; rung: HoldRung } | null
  }
  collateral: { survivedPct: number; collateralPct: number; leverage: number; usd: number }[]
  cost: { now: number; average: number; high: number; fees: number; breakEvenPct: number; ofMargin: { leverage: number; nowPct: number; averagePct: number; highPct: number }[] }
  target: number | null
  wrong: number
  wrongAssumed: boolean
  options: HoldOption[]
}

/** What the page asks. `times` is the position as a multiple of `money`; null = all the leverage setting carries. */
export type HoldQuery = {
  symbol: string
  side: HoldSide
  days: number
  money: number
  leverage: number
  times: number | null
  mode: HoldMode
  target: number | null
  wrong: number | null
  steps: number
  down: number | null
}

export const BLANK: HoldQuery = { symbol: '', side: 'long', days: 60, money: 1000, leverage: 20, times: null, mode: 'isolated', target: null, wrong: null, steps: 4, down: null }

export const DAYS = [3, 5, 7, 10, 14, 21, 30, 45, 60, 90, 120, 180, 270, 365]
export const STEPS = [2, 3, 4, 5, 6, 8, 10]
export const DOWNS = [10, 20, 30, 40, 50, 60]

const number = (s: string | null, min: number, max: number) => {
  const n = s == null || s.trim() === '' ? NaN : Number(s)
  return Number.isFinite(n) && n >= min && n <= max ? n : null
}

/** The page's inputs from its URL. Anything out of range falls back to the default, so an old link still opens. */
export function readQuery(p: URLSearchParams): HoldQuery {
  const leverage = Math.round(number(p.get('lev'), 1, 100) ?? BLANK.leverage)
  const times = number(p.get('times'), 0.1, 100)
  return {
    symbol: (p.get('symbol') ?? '').trim().toUpperCase().slice(0, 20),
    side: p.get('side') === 'short' ? 'short' : 'long',
    days: Math.round(number(p.get('days'), 1, 365) ?? BLANK.days),
    money: number(p.get('money'), 10, 10_000_000) ?? BLANK.money,
    leverage,
    times: times != null && times < leverage ? times : null,
    mode: p.get('mode') === 'cross' ? 'cross' : 'isolated',
    target: number(p.get('target'), 1e-9, 1e9),
    wrong: number(p.get('wrong'), 1e-9, 1e9),
    steps: Math.round(number(p.get('steps'), 2, 10) ?? BLANK.steps),
    down: number(p.get('down'), 5, 90),
  }
}

/** The URL's query string for the inputs, defaults left out. */
export function writeQuery(q: HoldQuery): string {
  const set = <K extends keyof HoldQuery>(k: K) => (q[k] === BLANK[k] || q[k] == null ? undefined : String(q[k]))
  return qs({
    symbol: q.symbol || undefined, side: set('side'), days: set('days'), money: set('money'), lev: set('leverage'), times: set('times'),
    mode: set('mode'), target: set('target'), wrong: set('wrong'), steps: set('steps'), down: set('down'),
  })
}

export const holdPath = (q: Partial<HoldQuery>) => `/hold${writeQuery({ ...BLANK, ...q })}`

const opt = (n: number | null) => n ?? undefined

export const holdPlan = (q: HoldQuery, signal?: AbortSignal) =>
  get<HoldPlan>(
    `/api/hold/plan${qs({
      symbol: q.symbol, side: q.side, days: q.days, money: q.money, leverage: q.leverage, mode: q.mode, steps: q.steps,
      exposure: q.times == null ? undefined : Math.round(q.times * q.money * 100) / 100,
      target: opt(q.target), wrong: opt(q.wrong), down: opt(q.down),
    })}`,
    signal,
  )

export const holdSurvival = (symbol: string, side: HoldSide, days: number, down?: number, signal?: AbortSignal) =>
  get<HoldSurvival>(`/api/hold/survival${qs({ symbol, side, days, down })}`, signal)

/** 93.3 → "93%", 0 → "0%", 0.4 → "<1%", 99.7 → ">99%": none and all are only said when they are. */
export function fmtShare(pct: number) {
  if (pct > 0 && pct < 1) return '<1%'
  if (pct < 100 && pct > 99) return '>99%'
  return `${Math.round(pct)}%`
}

/** 2.58 → "2.6×", 20 → "20×". */
export const fmtTimes = (x: number) => `${Math.round(x * 10) / 10}×`

/** A plan carried to the paper ticket: /trade/<symbol> reads it with readTicket. */
export type HoldTicket = { side: 'buy' | 'sell'; notional: number; leverage: number; stop: number | null; take: number | null; limit: number | null }

/** The paper ticket of `symbol`, filled in. It is only a form: the user still sends the order. */
export const ticketLink = (symbol: string, t: { side: HoldSide; size: number; lev: number; stop: number | null; take: number | null; limit?: number }) =>
  `/trade/${encodeURIComponent(symbol)}${qs({
    side: t.side === 'long' ? 'buy' : 'sell', from: 'hold', size: Math.floor(t.size * 100) / 100, lev: t.lev, stop: opt(t.stop), take: opt(t.take), limit: t.limit,
  })}`

/** The ticket link of a plan's first purchase, or of its step `step` as a limit order. The plan's stop, else its liquidation price, is the stop. */
export function ticketPath(p: HoldPlan, o: HoldOption, step = 0): string {
  const level = o.levels[step]
  return ticketLink(p.symbol, {
    side: p.side, size: level?.usd ?? o.notional, lev: Math.min(o.leverage, p.terms.maxLeverage), stop: o.stop ?? o.liquidation, take: p.target, limit: step > 0 ? level?.price : undefined,
  })
}

export function readTicket(p: URLSearchParams): HoldTicket | null {
  const notional = number(p.get('size'), 1, 1e9)
  if (p.get('from') !== 'hold' || notional == null) return null
  return {
    side: p.get('side') === 'sell' ? 'sell' : 'buy',
    notional,
    leverage: Math.round(number(p.get('lev'), 1, 100) ?? 1),
    stop: number(p.get('stop'), 1e-9, 1e9),
    take: number(p.get('take'), 1e-9, 1e9),
    limit: number(p.get('limit'), 1e-9, 1e9),
  }
}
