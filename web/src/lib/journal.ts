// The trading journal's client (contract "Trading journal"): types, requests and the words its codes stand for.
import { useEffect, useState } from 'react'
import { qs, request, send } from './api'
import { errorMessage } from './errors'
import type { LiveVenue } from './live'
import type { Calibration } from './sure'
import type { Credits } from './types'

export type Account = 'paper' | 'real'
export type Excursion = {
  status: 'measured' | 'pending' | 'unknown'
  reason: '' | 'short' | 'candles' | 'symbol' | 'mismatch' | 'open' | 'reset' | 'partial'
  bar: string
  best: number | null
  worst: number | null
  bestPct: number | null
  worstPct: number | null
  bestR: number | null
  worstR: number | null
  keptPct: number | null
}
export type Rating = 'good' | 'ok' | 'poor'
export type Note = {
  setup: string
  planStop: number | null
  planTarget: number | null
  planStopLate: boolean
  invalidation: string
  feeling: string
  mistakes: string[]
  rating: Rating | ''
  text: string
  skipped: boolean
  updatedAt: string
}
export type NotePatch = Partial<Omit<Note, 'planStopLate' | 'updatedAt'>>
export type JournalTrade = {
  id: string
  account: Account
  venue: string
  beforeReset: boolean
  symbol: string
  side: 'long' | 'short'
  status: 'open' | 'closed' | 'reset' | 'partial' // partial: over, but some of its fills are missing, so it has no result
  openedAt: string
  closedAt: string | null
  holdSec: number
  qty: number
  openQty: number
  entry: number
  exit: number | null
  notional: number
  gross: number
  fees: number
  funding: number
  pnl: number
  pnlPct: number
  fills: number
  adds: number
  reduces: number
  leverage: number | null
  stop: number | null
  stopFrom: 'order' | 'later' | 'plan' | ''
  stopsKnown: boolean
  target: number | null
  riskUsd: number | null
  r: number | null
  stopMoves: { closer: number; further: number; removed: number }
  source: string
  exitSource: string
  flags: string[]
  excursion: Excursion
  note: Note | null
  partial: boolean // some of its fills aren't known: the figures are of the part that is
  feesMissing: boolean // fees paid in another coin: not in `fees` or `pnl`
  fundingMissing: boolean // the source doesn't say what funding cost
  sure: { pct: number; at: string } | null // the chance the user gave it
  sureUntil: string | null // until when that can be said or changed; null = it can't any more
}
export type JournalFill = { id: string; side: 'buy' | 'sell'; qty: number; price: number; fee: number; feeOther: string; at: string; source: string; stop: number | null; target: number | null; note: string }
export type Level = { at: string; stop: number | null; target: number | null; auto: boolean }

export type Range = { value: number; low: number | null; high: number | null; n: number }
export type Mark = { id: string; symbol: string; pnl: number }
export type Summary = {
  trades: number
  early: boolean
  wins: number
  losses: number
  winRate: Range | null
  pnl: number
  avgWin: number | null
  avgLoss: number | null
  expectancy: Range | null
  expectancyR: Range | null
  profitFactor: number | null
  drawdown: { usd: number; from: string; to: string; recovered: boolean } | null
  fees: number
  funding: number
  grossProfit: number
  feesPct: number | null
  fundingPct: number | null
  best: Mark | null
  worst: Mark | null
  pnlWithoutBest: number | null
}
export type GroupRow = { key: string; trades: number; early: boolean; winRate: Range; pnl: number; expectancy: Range; avgR: number | null; rTrades: number }
export type Group = { by: string; rows: GroupRow[] }
export type Pattern = { id: string; verdict: 'early' | 'clear' | 'unclear'; tone: 'good' | 'bad' | 'neutral'; title: string; evidence: string[]; trades: string[]; n: number }
export type Day = { date: string; pnl: number; trades: number; wins: number }
export type Counts = Record<Account, { closed: number; open: number } | null>
export type Stats = Summary & {
  account: Account
  zone: string
  open: number
  cutByReset: number
  beforeReset: number
  skipped: number
  partial: number
  feesMissing: number
  fundingMissing: number
  unverified: number
  accounts: RealAccount[]
  groups: Group[]
  patterns: Pattern[]
  daily: Day[]
  counts: Counts
  measuring: number
  sure: Calibration
}
/** A real account the journal read, and how far its history goes. */
export type RealAccount = { name: string; venue: LiveVenue; since: string | null; reading: boolean; limited: boolean; problem: string; syncedAt: string | null }
export type Point = { kind?: 'good' | 'bad' | 'watch'; text: string; trades: string[] }
export type Review = {
  id: string
  account: Account
  weekStart: string
  zone: string
  status: 'running' | 'completed' | 'failed'
  error: string
  trades: number
  pnl: number
  review: { headline: string; points: Point[]; keep: Point; change: Point; summary: Summary } | null
  createdAt: string
  completedAt: string | null
}
export type Week = {
  account: Account
  start: string
  zone: string
  over: boolean
  summary: Summary
  previous: Summary
  all: Summary
  trades: JournalTrade[]
  unrated: number
  patterns: Pattern[]
  reviews: Review[]
  measuring: number
}
export type JournalSettings = { setups: string[]; prompt: boolean }
export type JournalFilter = {
  account?: Account
  status?: 'open' | 'closed'
  symbol?: string
  side?: 'long' | 'short'
  setup?: string
  source?: string
  from?: string // YYYY-MM-DD in the user's zone, like `to`
  to?: string
  since?: 'reset'
}
export type TradesPage = { trades: JournalTrade[]; nextCursor: string | null; total: number; counts: Counts; measuring: number; skipped: number }

/** What a closed trade's exit turned out to be, 20 days later. `estimate`: it rests on a replay, or on another venue's prices. */
export type Verdict = { id: 'stock' | 'leverage' | 'early' | 'right' | 'close' | 'soon' | 'unknown'; title: string; text: string; estimate: boolean }
export type ExitDay = {
  day: number
  at: string | null // that day's close; null past the exchange's calendar
  status: 'measured' | 'later' | 'unknown'
  price: number | null
  movePct: number | null // from the exit, in the trade's direction
  usd: number | null // the same for the position, before funding
  held: 'yes' | 'no' | 'unknown' // would the position still have been there at its own leverage
}
/** The position kept at one leverage. `leverage` 0: none, or not known. */
export type Rung = { leverage: number; status: 'survived' | 'liquidated' | 'unclear' | 'backed' | 'unknown'; at: string | null; pnl: number; margin: number; real: boolean }
export type ExitReview = {
  status: 'measured' | 'waiting' | 'pending' | 'unknown'
  reason: string
  verdict: Verdict
  exit: number
  qty: number
  exits: number
  unit: 'trading day' | 'day'
  city: string
  days: ExitDay[]
  own: Rung
  rungs: Rung[]
  asOf: string | null // the moment `own` and `rungs` stand at
  over: boolean // asOf is the 20th day
  prices: { source: string; bar: string; same: boolean; split: boolean }
  notes: string[]
}
export type ExitSummary = {
  account: Account
  closed: number
  judged: number
  early: boolean // under `need` judged trades: `verdicts` is empty
  need: number
  soon: number
  unknown: number
  pending: number
  older: number
  verdicts: { id: Verdict['id']; trades: number; share: Range; ids: string[] }[]
  leverage: { key: string; trades: number; early: boolean; verdicts: Partial<Record<Verdict['id'], number>> | null }[]
  recent: { id: string; symbol: string; side: 'long' | 'short'; closedAt: string; leverage: number | null; verdict: Verdict }[]
}

/** The browser's time zone: days, weekdays and hours are the user's. */
export const zone = () => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'

const get = <T>(path: string, signal?: AbortSignal) => request<T>('GET', `/api/journal/${path}`, undefined, signal)
const seg = encodeURIComponent

export const journal = {
  trades: (f: JournalFilter & { limit?: number; before?: string } = {}, signal?: AbortSignal) => get<TradesPage>(`trades${qs({ ...f, tz: zone() })}`, signal),
  /** The filtered round trips as a CSV file. */
  csv: async (f: JournalFilter = {}): Promise<Blob> => (await send('GET', `/api/journal/trades.csv${qs({ ...f, tz: zone() })}`)).blob(),
  trade: (id: string, signal?: AbortSignal) => get<{ trade: JournalTrade; fills: JournalFill[]; levels: Level[]; setups: string[] }>(`trades/${seg(id)}`, signal),
  /** What the price did after a closed trade, and whether the position would have lasted. */
  exit: (id: string, signal?: AbortSignal) => get<{ exit: ExitReview }>(`trades/${seg(id)}/exit`, signal),
  exits: (f: JournalFilter = {}, signal?: AbortSignal) => get<ExitSummary>(`exits${qs({ ...f, tz: zone() })}`, signal),
  /** Changes the fields sent and leaves the others. */
  note: (id: string, patch: NotePatch) => request<{ trade: JournalTrade }>('PATCH', `/api/journal/trades/${seg(id)}/note`, patch),
  stats: (f: JournalFilter = {}, signal?: AbortSignal) => get<Stats>(`stats${qs({ ...f, tz: zone() })}`, signal),
  settings: (signal?: AbortSignal) => get<{ settings: JournalSettings }>('settings', signal),
  saveSettings: (s: JournalSettings) => request<{ settings: JournalSettings }>('PUT', '/api/journal/settings', s),
  prompt: () => get<{ trade: JournalTrade | null; setups: string[] }>('prompt'),
  week: (account: Account, start?: string, signal?: AbortSignal) => get<Week>(`week${qs({ account, start, tz: zone() })}`, signal),
  reviews: (account: Account, before?: string, signal?: AbortSignal) => get<{ reviews: Review[]; nextCursor: string | null }>(`reviews${qs({ account, before })}`, signal),
  startReview: (account: Account, weekStart: string) => request<{ review: Review; credits: Credits }>('POST', '/api/journal/reviews', { account, weekStart, zone: zone() }),
  review: (id: string, signal?: AbortSignal) => get<{ review: Review }>(`reviews/${seg(id)}`, signal),
  deleteReview: (id: string) => request<void>('DELETE', `/api/journal/reviews/${seg(id)}`),
}

/** Reads again whenever `key` changes; what was read before stays up meanwhile and after a failure. */
export function useRead<T>(key: string, read: (signal: AbortSignal) => Promise<T>, fallback: string) {
  const [state, setState] = useState<{ value: T | null; key: string; error: string }>({ value: null, key: '', error: '' })
  const [nonce, setNonce] = useState(0)
  useEffect(() => {
    const ctrl = new AbortController()
    setState((s) => (s.error ? { ...s, error: '' } : s))
    read(ctrl.signal).then(
      (value) => ctrl.signal.aborted || setState({ value, key, error: '' }),
      (err) => ctrl.signal.aborted || setState((s) => ({ ...s, error: errorMessage(err, fallback) })),
    )
    return () => ctrl.abort()
    // `read` is new on every render; `key` says what it reads.
  }, [key, nonce])
  return {
    ...state,
    stale: state.key !== key,
    reload: () => setNonce((n) => n + 1),
    setValue: (value: T) => setState({ value, key, error: '' }),
  }
}

// ── Words ──

/** Below this many trades a figure is a range, not a verdict (journal.MinTrades). */
export const MIN_TRADES = 20

export const FEELINGS: [code: string, label: string][] = [
  ['calm', 'Calm'],
  ['confident', 'Confident'],
  ['nervous', 'Nervous'],
  ['fomo', 'Afraid to miss out'],
  ['frustrated', 'Frustrated'],
]
export const RATINGS: [code: Rating, label: string][] = [
  ['good', 'Good decision'],
  ['ok', 'OK'],
  ['poor', 'Poor decision'],
]
export const MISTAKES: [code: string, label: string][] = [
  ['no_plan', 'No plan'],
  ['chased', 'Chased the price'],
  ['too_big', 'Too big'],
  ['no_stop', 'No stop'],
  ['moved_stop', 'Moved my stop'],
  ['early_exit', 'Got out too early'],
  ['late_exit', 'Got out too late'],
  ['revenge', 'Trying to win it back'],
]
/** Facts the API found in the trade itself. */
const FLAGS: Record<string, string> = {
  after_loss: 'Opened right after a loss',
  no_stop: 'No stop',
  stop_further: 'Stop moved further away',
  stop_removed: 'Stop removed',
  gave_back: 'Was up, ended down',
  oversized: 'Twice your usual size',
  liquidated: 'Liquidated',
}
export const flagLabel = (f: string) => FLAGS[f] ?? f

/** The verdicts of the exit review, as the summary counts them. */
export const VERDICTS: Record<Verdict['id'], string> = {
  stock: 'The price went against you',
  leverage: 'The leverage was the problem',
  early: 'You left early',
  right: 'The exit was right',
  close: 'It made no real difference',
  soon: 'Too soon to say',
  unknown: 'Not known',
}

const SOURCE: Record<string, string> = {
  manual: 'By hand', copilot: 'Copilot plan', agent: 'AI card', portfolio: 'AI portfolio', stop_loss: 'Stop loss', take_profit: 'Take profit',
  trailing_stop: 'Trailing stop', break_even: 'Break-even stop', autopilot: 'Autopilot', alert: 'Alert', copy: 'Copy plan', liquidation: 'Liquidation',
  exchange: 'On the exchange', stop_order: 'Stop or target order', adl: 'The exchange (forced)', delisting: 'Delisting',
}
export const sourceLabel = (s: string) => SOURCE[s] ?? (s || 'Not known')

/** How the breakdown can be cut, in the order the menu lists them. */
export const GROUPS: Record<string, { label: string; none?: string; keys?: Record<string, string> }> = {
  setup: { label: 'Setup', none: 'No setup tag' },
  symbol: { label: 'Symbol' },
  side: { label: 'Side', keys: { long: 'Long', short: 'Short' } },
  source: {
    label: 'Who opened it',
    keys: { hand: 'By hand', ai: 'AI card or plan', autopilot: 'Autopilot', alert: 'Alert', portfolio: 'AI portfolio', copy: 'Copy plan', exchange: 'On the exchange' },
  },
  rating: { label: 'Your rating of the decision', none: 'Not rated', keys: { good: 'Good', ok: 'OK', poor: 'Poor' } },
  feeling: { label: 'How you felt', none: 'Not noted', keys: Object.fromEntries(FEELINGS) },
  mistake: { label: 'Mistakes you noted', none: 'None noted', keys: Object.fromEntries(MISTAKES) },
  weekday: { label: 'Weekday' },
  hour: { label: 'Hour of the day' },
  hold: {
    label: 'Holding time',
    keys: { '<15m': 'Under 15 min', '15m-1h': '15 min to 1 h', '1h-4h': '1 to 4 h', '4h-1d': '4 h to 1 day', '1d-3d': '1 to 3 days', '3d-7d': '3 to 7 days', '>7d': 'Over 7 days' },
  },
  leverage: { label: 'Leverage', none: 'None set', keys: { '1x': '1x', '2x-5x': '2x to 5x', '6x-10x': '6x to 10x', '11x-20x': '11x to 20x', '>20x': 'Over 20x' } },
  exit: { label: 'How it ended', none: 'Not known', keys: { hand: 'Closed by hand', stop_loss: 'Stop loss', trailing_stop: 'Trailing stop', break_even: 'Break-even stop', take_profit: 'Take profit', liquidation: 'Liquidation', automation: 'Automation', exchange: 'On the exchange', stop_order: 'Stop or target order', adl: 'Closed by the exchange (forced)', delisting: 'Delisting' } },
}
export function groupKey(by: string, key: string) {
  const g = GROUPS[by]
  if (key === 'none' && g?.none) return g.none
  if (by === 'hour') return `${key.padStart(2, '0')}:00 to ${key.padStart(2, '0')}:59`
  return g?.keys?.[key] ?? key
}

const UNKNOWN: Record<Excursion['reason'], string> = {
  '': 'Not known',
  short: 'It was held for too short a time for our candles',
  candles: 'There are no candles for that time',
  symbol: 'Foretrade has no prices for this market',
  mismatch: "The candles don't match your fill prices",
  open: 'The candles could not be read just now',
  reset: 'The account was reset while it was open',
  partial: 'Some of its fills are missing',
}
export const excursionReason = (x: Excursion) => (x.status === 'pending' ? 'Being read from the candles. Come back in a minute' : UNKNOWN[x.reason] ?? UNKNOWN[''])

/** 9000 → "2h 30m": two parts at most. */
export function fmtHold(sec: number) {
  if (!Number.isFinite(sec) || sec < 60) return 'under a minute'
  const m = Math.floor(sec / 60)
  const [d, h] = [Math.floor(m / 1440), Math.floor((m % 1440) / 60)]
  return d ? `${d}d ${h}h` : h ? `${h}h ${m % 60}m` : `${m}m`
}

/** 1.234 → "+1.2R". */
export const fmtR = (r: number | null | undefined) => (r == null || !Number.isFinite(r) ? '—' : `${r > 0.049 ? '+' : ''}${(Math.abs(r) < 0.05 ? 0 : r).toFixed(1)}R`)
