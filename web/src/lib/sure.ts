// "How sure are you?": the chance the user gives a trade before it, and what came of it (contract "How sure you were").
import { request } from './api'
import type { JournalTrade, Range } from './journal'

/** The answers there are, in percent (paper.SureLevels). */
export const SURE_LEVELS = [30, 40, 50, 60, 70, 80, 90] as const
export type SureLevel = (typeof SURE_LEVELS)[number]

/** What "it works" means, everywhere the question or its answer is shown. */
export const WORKS = 'closes with a profit after fees and funding'

export type SureRow = { said: number; trades: number; worked: number; rate: Range; verdict: 'early' | 'over' | 'under' | 'fits' | 'unclear' }
export type Calibration = {
  trades: number // closed, with an answer
  need: number
  open: number
  noResult: number
  costsMissing: number
  headline: string
  detail: string
  all: SureRow | null // null until there are `need` trades, as `score`
  levels: SureRow[]
  score: { brier: number; average: number; averagePct: number; verdict: 'too_few' | 'ahead' | 'no_edge' | 'behind'; need: number } | null
}

/** Says, changes or (null) takes back the answer on an open trade, while `sureUntil` allows it. */
export const saySure = (id: string, pct: SureLevel | null) => request<{ trade: JournalTrade }>('PUT', `/api/journal/trades/${encodeURIComponent(id)}/sure`, { pct })
