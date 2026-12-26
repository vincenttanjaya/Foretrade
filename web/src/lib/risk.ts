// Risk of everything together (contract section of that name): GET /api/risk and /api/risk/what-if.
import { get, qs } from './api'

export type RiskSide = 'long' | 'short'
export type RiskGroup = 'chips' | 'stocks' | 'coins' | 'other'
export type RiskFate = 'liquidated' | 'maybe' | 'kept' | 'unknown' | 'none'

export type RiskPast = {
  kind: 'day' | 'week' | 'gap' | 'shock'
  from: string // YYYY-MM-DD; a weekend's Saturday
  to: string
  weekend: boolean
  pnl: number
  equityPct: number | null
  fate: RiskFate
  on: string // the day of the liquidation, '' without one
  lost: string[] // isolated positions liquidated on their own margin
  need: number // collateral short at a day's end
  needLow: number // with every position at its worst price of the day at once
  moves: { symbol: string; movePct: number; pnl: number }[]
  missing: string[] // not listed then, counted as unmoved
  missingPct: number
}
export type RiskHistory = {
  days: number
  from: string
  to: string
  liquidated: number // of the days
  maybe: number
  need: number // more collateral that would have outlasted every day at its end
  worstDays: RiskPast[]
  worstWeeks: RiskPast[]
  worstGaps: RiskPast[]
}
export type RiskSummary = {
  gross: number
  net: number
  equity: number | null
  past: RiskHistory
  roomPct: number | null // null: no move does, or unknown when !roomKnown
  roomOf: string
  roomKnown: boolean
  bets: {
    effective: number
    positions: number
    days: number
    usualDay: number
    clusters: { symbols: string[]; riskPct: number; exposurePct: number; rho: number }[]
    hedges: { a: string; b: string; rho: number }[]
  } | null
  market: { usd: number; corr: number; days: number } | null
}
export type RiskPosition = {
  symbol: string
  name: string
  known: boolean
  side: RiskSide
  value: number | null
  isolated: boolean
  group: RiskGroup
  sharePct: number | null
  riskPct: number | null
  source: string
  from: string
  sessions: number
  estimated: boolean
  leftOut: '' | 'short' | 'none' | 'unread' | 'unpriced' | 'small'
}
export type RiskCut = { symbol: string; close: number; saves: number; perDollar: number; worst: number; worstOn: string }
export type RiskBook = RiskSummary & {
  id: string
  account: 'paper' | 'real'
  label: string
  liquidates: boolean
  estimated: boolean
  syncedAt: string | null
  problem: string
  answer: string[]
  positions: RiskPosition[]
  leftOutPct: number
  cut: RiskCut | null
  cuts: RiskCut[]
  notes: string[]
}
export type RiskCompared = RiskSummary & { leftOut: string[]; shock: RiskPast | null }
export type RiskTrade = { symbol: string; side: RiskSide; size: number; leverage: number; fee: number; fits: boolean | null }
export type RiskTrial = { book: string; account: 'paper' | 'real'; before: RiskCompared; after: (RiskCompared & { trade: RiskTrade }) | null }

/** What the page asks: moves in percent, 0 = stands still, and one more trade. */
export type RiskQuery = Record<RiskGroup, number> & { book: string; symbol: string; side: RiskSide; size: number; leverage: number }

export const GROUPS: { key: RiskGroup; label: string }[] = [
  { key: 'chips', label: 'Chip stocks' },
  { key: 'stocks', label: 'Other stocks' },
  { key: 'coins', label: 'Coins' },
  { key: 'other', label: 'Gold and the rest' },
]
export const RISK_BLANK: RiskQuery = { book: '', chips: 0, stocks: 0, coins: 0, other: 0, symbol: '', side: 'long', size: 1000, leverage: 20 }
/** How far a slider goes. The API takes more, but a day beyond this is not a slider's business. */
export const MOVES = { min: -50, max: 30 }

const number = (s: string | null, min: number, max: number) => {
  const n = s == null || s.trim() === '' ? NaN : Number(s)
  return Number.isFinite(n) && n >= min && n <= max ? n : null
}

/** The page's inputs from its URL. Anything out of range falls back to the default, so an old link still opens. */
export function readRisk(p: URLSearchParams): RiskQuery {
  const move = (g: RiskGroup) => Math.round(number(p.get(g), MOVES.min, MOVES.max) ?? 0)
  return {
    book: (p.get('book') ?? '').slice(0, 60),
    chips: move('chips'), stocks: move('stocks'), coins: move('coins'), other: move('other'),
    symbol: (p.get('symbol') ?? '').trim().toUpperCase().slice(0, 20),
    side: p.get('side') === 'short' ? 'short' : 'long',
    size: number(p.get('size'), 1, 100_000_000) ?? RISK_BLANK.size,
    leverage: Math.round(number(p.get('lev'), 1, 200) ?? RISK_BLANK.leverage),
  }
}

/** The URL's query string for the inputs, defaults left out. */
export function writeRisk(q: RiskQuery): string {
  const set = <K extends keyof RiskQuery>(k: K) => (q[k] === RISK_BLANK[k] ? undefined : String(q[k]))
  return qs({
    book: set('book'), chips: set('chips'), stocks: set('stocks'), coins: set('coins'), other: set('other'),
    ...(q.symbol && { symbol: q.symbol, side: set('side'), size: set('size'), lev: set('leverage') }),
  })
}

export const riskPath = (q: Partial<RiskQuery>) => `/risk${writeRisk({ ...RISK_BLANK, ...q })}`

/** Something is asked: a move or a trade. */
export const asked = (q: RiskQuery) => q.symbol !== '' || GROUPS.some((g) => q[g.key] !== 0)

export const readBooks = (signal?: AbortSignal) => get<{ at: string; books: RiskBook[] }>('/api/risk', signal)

export const riskWhatIf = (q: RiskQuery, signal?: AbortSignal) => {
  const move = (g: RiskGroup) => q[g] || undefined
  return get<RiskTrial>(
    `/api/risk/what-if${qs({
      book: q.book, chips: move('chips'), stocks: move('stocks'), coins: move('coins'), other: move('other'),
      ...(q.symbol && { symbol: q.symbol, side: q.side, size: q.size, leverage: q.leverage }),
    })}`,
    signal,
  )
}
