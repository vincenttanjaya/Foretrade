// Conviction ideas (docs/API-CONTRACT.md "Conviction ideas"): the types, the client and the few formatters its views share.
import { request } from './api'
import type { Alert, Credits } from './types'

export type Fit = 'fits' | 'fits_warnings' | 'close' | 'no' | 'not_enough'
export type Verdict = 'pass' | 'mixed' | 'fail' | 'unknown'
export type PartSum = { verdict: Verdict; passed: number; made: number }

export type Idea = {
  symbol: string
  name: string
  venue: string
  perp: boolean
  region: string
  sector: string
  currency: string
  price: number
  priceDate: string
  fit: Fit
  reason: string // why there is not enough data, else ''
  business: PartSum
  cheap: PartSum
  pressure: PartSum
  warnings: string[]
  serious: boolean
  pe: number | null
  peMedian: number | null
  peDiscountPct: number | null
  epsGrowthPct: number | null
  from52wPct: number | null
  accountsTo: string
  spark: number[]
  saved: boolean
  summary: string
}

/** Picks against one thing: an index, or the rest of the list. Differences are in percentage points, ranges are 90%. */
export type PickScore = {
  n: number
  beat: number
  medianPct: number | null
  medianRange: [number, number] | null
  averagePct: number | null
  averageRange: [number, number] | null
  stretches: number // separate periods as long as the one measured
  status: ProofStatus
  text: string
}
export type ProofStatus = 'too_few' | 'unclear' | 'better' | 'worse'
export type PickLine = {
  months: number
  n: number
  gone: number // stopped trading, counted at the last price
  medianPct: number | null
  index: PickScore // prices only
  list: PickScore // with dividends
  noDividend: number
  noIndex: number
}
export type IdeaPick = { symbol: string; name: string; fit: string; pickedOn: string; price: number | null; currency: string; to: string; changePct: number | null; indexPct: number | null; index: string; gone: boolean }
export type VerdictTally = { n: number; recovered: number }
export type VerdictLine = { months: number; temporary: VerdictTally; lasting: VerdictTally; differencePct: number | null; range: [number, number] | null; stretches: number; status: ProofStatus; text: string }
/** "Has this worked?" (GET /api/value/record). */
export type IdeaProof = {
  rule: string
  forward: { since: string; count: number; status: ProofStatus; text: string; lines: PickLine[]; picks: IdeaPick[] /* newest 100 */ }
  past: {
    state: 'off' | 'waiting' | 'running' | 'done'
    read: number
    of: number
    finishedAt: string | null
    from: string
    to: string
    dates: number
    companies: number
    judged: number
    thin: number
    dated: number
    picks: number
    unread: number
    lines: PickLine[]
    status: ProofStatus
    text: string
    biases: { text: string; leans: 'flatters' | 'harms' | 'either' }[]
  }
  verdicts: { rule: string; count: number; waiting: number; other: number; lines: VerdictLine[] }
}

export type IdeaBoard = {
  ideas: Idea[]
  total: number
  counts: Record<Fit, number> // under every filter but fit
  covered: number
  read: number
  sectors: string[]
  asOf: string | null
  rankedBy: string
  tested: string
  sec: boolean
  running: boolean
}

export type CheckState = 'pass' | 'fail' | 'unknown' | 'na'
export type Check = { key: string; label: string; state: CheckState; text: string; to: string; filed: string; filedEstimated: boolean; source: string; url: string; must: boolean }
export type Part = { verdict: Verdict; passed: number; failed: number; unknown: number; checks: Check[] }
export type TrapCheck = { key: string; label: string; state: 'raised' | 'clear' | 'unknown'; text: string }
export type MeasureGroup = 'valuation' | 'growth' | 'quality' | 'balance' | 'price'
export type ValueMeasure = { key: string; group: MeasureGroup; label: string; value: number; unit: string; text: string; note: string; to: string; filed: string; filedEstimated: boolean; source: string; url: string }
export type ValueQuarter = { to: string; half?: boolean; revenue: number | null; revenueGrowthPct: number | null; operatingMarginPct: number | null; eps: number | null; epsYearAgo: number | null; filed: string; filedEstimated: boolean; derived: boolean }
export type DatedValue = { date: string; value: number }

export type Claim = { text: string; by: string; sources: number[] } // sources: 1-based into the note's sources
export type WhyDown = {
  whatHappened: Claim[]
  verdict: 'temporary' | 'structural' | 'mixed' | 'unclear'
  verdictWhy: Claim
  marketFears: Claim[]
  provesRight: Claim[]
  provesWrong: Claim[]
  bearCase: Claim
  thesis: { statement: string; invalidation: string }
  dropped: number
}
export type IdeaNote = {
  id: string
  symbol: string
  status: 'running' | 'done' | 'failed'
  createdAt: string
  finishedAt: string | null
  price: number
  priceDate: string
  currency: string
  note: WhyDown | null
  sources: { title: string; url: string; source: string; publishedAt: string | null; read: boolean }[]
  error: string
  credits: number
  refunded: boolean
}

export type IdeaSave = { at: string; price: number | null; currency: string }

export type IdeaStock = {
  symbol: string
  name: string
  venue: string
  perp: boolean
  region: string
  sector: string
  cyclical: boolean
  currency: string
  accountsCurrency: string
  price: number
  priceDate: string
  high52wOn: string
  fit: Fit
  reason: string
  summary: string
  business: Part
  cheap: Part
  pressure: Part
  trap: TrapCheck[]
  warnings: number
  serious: boolean
  measures: ValueMeasure[]
  quarters: ValueQuarter[] // newest 8, oldest first
  peHistory: { median: number; low: number; high: number; percentile: number; since: string; weeks: number; skipped: number; points: DatedValue[] } | null
  prices: DatedValue[]
  leverage: { days: number; dips: { pct: number; weekPct: number; monthPct: number }[]; worstDay: { pct: number; date: string } | null; text: string } | null
  source: string
  sourceUrl: string
  measuredAt: string | null
  tested: string
  saved: IdeaSave | null
  note: IdeaNote | null
  noteCost: number
  canNote: boolean
}

export type IdeaQuery = { fit?: 'ideas' | Fit; perp?: boolean; region?: string; sector?: string; q?: string; saved?: boolean; sort?: string; limit?: number; offset?: number }

const id = encodeURIComponent

export const valueApi = {
  ideas: (query: IdeaQuery = {}, signal?: AbortSignal) => {
    const q = new URLSearchParams()
    for (const [k, v] of Object.entries(query)) if (v) q.set(k, String(v))
    const s = q.toString()
    return request<IdeaBoard>('GET', `/api/value/ideas${s && `?${s}`}`, undefined, signal)
  },
  record: (signal?: AbortSignal) => request<IdeaProof>('GET', '/api/value/record', undefined, signal),
  stock: (symbol: string, signal?: AbortSignal) => request<IdeaStock>('GET', `/api/value/stocks/${id(symbol)}`, undefined, signal),
  save: (symbol: string) => request<IdeaSave>('PUT', `/api/value/saves/${id(symbol)}`),
  unsave: (symbol: string) => request<void>('DELETE', `/api/value/saves/${id(symbol)}`),
  askWhy: (symbol: string) => request<{ note: IdeaNote; credits: Credits }>('POST', '/api/value/notes', { symbol }),
  note: (noteId: string) => request<IdeaNote>('GET', `/api/value/notes/${id(noteId)}`),
  /** The existing scheduled thesis review (Automations), filled in. */
  review: (symbol: string, thesis: { statement: string; invalidation: string }) =>
    request<{ alert: Alert }>('POST', '/api/alerts', {
      trigger: 'schedule', action: 'research', symbol, thesis, notifyWhen: 'changed', ...REVIEW,
      prompt: `Review the investment thesis for ${symbol} against current evidence and its invalidation condition.`,
    }),
}

/** When a tracked thesis is reviewed: off the hour, when scheduled runs are not queueing. */
export const REVIEW = { every: 'week', weekday: 1, at: '13:07' } as const
export const REVIEW_CREDITS = 2 // docs/API-CONTRACT.md: what one scheduled research run costs

export const FIT_LABEL: Record<Fit, string> = {
  fits: 'Fits',
  fits_warnings: 'Fits, with warnings',
  close: 'Close',
  no: 'Does not fit',
  not_enough: 'Not enough data',
}

/** "23 Dec 2026", as the server's sentences on these pages write a day. Date-only strings are calendar dates: no time zone. */
export function fmtDay(iso: string | null | undefined) {
  const d = new Date(iso ?? '')
  if (Number.isNaN(d.getTime())) return '—'
  return d.toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric', ...(iso!.length === 10 ? { timeZone: 'UTC' } : {}) }).replace('Sept', 'Sep')
}

/** "USD 104.52", "KRW 272,000": a listing's own currency, by its code, since the app's $ figures are US dollars. */
export function fmtLocal(n: number | null | undefined, currency: string) {
  if (typeof n !== 'number' || !Number.isFinite(n) || n === 0) return '—'
  const d = Math.abs(n) >= 10_000 ? 0 : 2
  return `${currency} ${n.toLocaleString('en-US', { minimumFractionDigits: d, maximumFractionDigits: d })}`
}

/** "16.0×"; a dash when there is none. */
export const fmtTimes = (n: number | null | undefined) => (typeof n === 'number' && Number.isFinite(n) ? `${n.toFixed(n >= 100 ? 0 : 1)}×` : '—')
