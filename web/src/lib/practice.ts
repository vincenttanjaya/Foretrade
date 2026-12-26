// Practice on past charts (contract "Practice"): the client, the types and the words. practiceQuote.ts has the ticket's sums.
import { get, qs, request } from './api'
import type { Range } from './journal'

export type Market = 'us' | 'asia' | 'coin' | 'surprise'
export type BarSize = '1h' | '4h' | '1d'
export type Side = 'long' | 'short'
export type FillKind = 'open' | 'add' | 'close' | 'stop' | 'target' | 'liquidation' | 'end'
export type PracticeCandle = { day: number; o: number; h: number; l: number; c: number } // day 0: the last one before the first step
export type PracticeFill = { bar: number; side: 'buy' | 'sell'; kind: FillKind; price: number; usd: number; fee: number; pnl: number | null }
export type PracticeTerms = {
  venue: string
  asOf: string
  maxLeverage: number
  feeRate: number
  slippage: number
  tiers: { upTo: number; maxLeverage: number; maintenanceRate: number }[]
  fundingPct: number // per 8 hours, an estimate
  minOrderUsd: number
}
export type PracticePosition = {
  side: Side
  qty: number
  value: number
  entry: number
  leverage: number
  margin: number
  pnl: number
  pnlPct: number // of the account
  stop: number | null
  target: number | null
  liquidation: number | null
  riskPct: number // of the account, from the entry to the stop or the liquidation
  openBar: number
}
export type PracticeTrade = {
  side: Side
  leverage: number
  openBar: number
  closeBar: number
  entry: number
  exit: number
  adds: number
  pnl: number
  pnlPct: number
  end: FillKind
  stopFirst: boolean
  further: number
  riskPct: number
}
export type Check = { key: 'stop' | 'moved' | 'risk'; ok: boolean | null; text: string }
export type PracticeResult = {
  endUsd: number
  returnPct: number
  holdPct: number
  onePct: number
  worstPct: number
  holdWorstPct: number
  oneWorstPct: number
  fees: number
  funding: number // < 0 = paid
  liquidations: number
  early: boolean
  trades: PracticeTrade[]
  fills: PracticeFill[]
  curve: number[]
  holdCurve: number[]
  discipline: { held: boolean; checks: Check[] } | null
}
export type Reveal = {
  symbol: string
  name: string
  source: string
  currency: string
  from: string
  to: string
  factor: number
  tradable: boolean
  ownListed: boolean
  ownLeverage: number
}
export type Round = {
  id: string
  status: 'open' | 'finished'
  version: number
  market: Market
  barSize: BarSize
  scaled: boolean
  start: number // the index of the last bar before the first step
  bar: number // steps taken
  bars: number // steps in the round
  first: number // the index of candles[0]
  candles: PracticeCandle[]
  startUsd: number
  riskRule: number | null
  terms: PracticeTerms
  account: { equity: number; returnPct: number; freeMargin: number; worstPct: number; fees: number; funding: number; liquidations: number } | null
  position: PracticePosition | null
  fills: PracticeFill[]
  reveal: Reveal | null
  result: PracticeResult | null
  createdAt: string
}
export type PracticeStats = {
  rounds: number
  traded: number
  early: boolean
  won: Range | null
  average: Range | null
  againstHold: Range | null
  againstOne: Range | null
  worstPct: number | null
  liquidated: number
  stoppedEarly: number
  disciplined: { held: number; broken: number; avgHeld: Range | null; avgBroken: Range | null } | null
  notes: string[]
}
export type Done = {
  id: string
  market: Market
  barSize: BarSize
  symbol: string
  name: string
  from: string
  to: string
  bars: number
  barsTotal: number
  returnPct: number
  holdPct: number
  onePct: number
  worstPct: number
  trades: number
  liquidations: number
  disciplined: boolean | null
  finishedAt: string
}
export type NewRound = { market: Market; barSize: BarSize; bars: number; realPrices: boolean }
export type Step =
  | { action: 'next' | 'close' | 'finish' }
  | { action: 'levels'; stop: number | null; target: number | null }
  | { action: 'buy' | 'sell'; leverage: number; marginPct?: number; riskPct?: number; stop: number | null; target: number | null }

const base = '/api/practice'
export const practice = {
  home: (signal?: AbortSignal) => get<{ round: Round | null; stats: PracticeStats }>(base, signal),
  start: (q: NewRound) => request<{ round: Round }>('POST', `${base}/rounds`, q),
  round: (id: string, signal?: AbortSignal) => get<{ round: Round }>(`${base}/rounds/${encodeURIComponent(id)}`, signal),
  rounds: (before?: string, signal?: AbortSignal) => get<{ rounds: Done[]; nextCursor: string }>(`${base}/rounds${qs({ limit: 10, before })}`, signal),
  step: (r: Round, step: Step) => request<{ round: Round }>('POST', `${base}/rounds/${r.id}/steps`, { version: r.version, ...step }),
}

/** A step's answer holds only the bars that are new. */
export const merge = (old: Round, now: Round): Round => (now.first === 0 ? now : { ...now, first: 0, candles: [...old.candles.slice(0, now.first), ...now.candles] })

export const MARKETS: [Market, string][] = [['surprise', 'Surprise me'], ['us', 'US stock'], ['asia', 'Asian stock'], ['coin', 'Coin']]
export const SIZES: [BarSize, string][] = [['1d', '1 day'], ['4h', '4 hours'], ['1h', '1 hour']]
export const barWord = (s: BarSize) => ({ '1d': '1-day', '4h': '4-hour', '1h': '1-hour' })[s]
export const LENGTHS = [30, 60, 120]
export const marketLabel = (m: Market) => MARKETS.find(([k]) => k === m)?.[1] ?? m

/** Six figures at most and no currency: a round does not say what its prices are in. */
export const fmtPx = (n: number | null | undefined) =>
  n == null || !Number.isFinite(n) ? '—' : n.toLocaleString('en-US', Math.abs(n) >= 1 ? { minimumFractionDigits: 2, maximumFractionDigits: Math.abs(n) >= 100 ? 2 : 3 } : { maximumSignificantDigits: 4 })

/** `pct` away from the price on the losing or the winning side, as a price to send. */
export const away = (price: number, pct: number, d: 1 | -1) => Number((price * (1 + (d * pct) / 100)).toPrecision(6))

export const FILL_WORDS: Record<FillKind, string> = { open: 'Opened', add: 'Added', close: 'Closed', stop: 'Stopped out', target: 'Target hit', liquidation: 'Liquidated', end: 'Closed at the end' }

/** Bar i's date in a finished round, YYYY-MM-DD: `from` is day 0's. */
export const barDate = (from: string, day: number) => new Date(Date.parse(from) + day * 86_400_000).toISOString().slice(0, 10)
