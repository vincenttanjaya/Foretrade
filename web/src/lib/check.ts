// Could a backtest be luck? (contract "POST /api/strategies/check")
import { request } from './api'
import type { PerpOptions } from './perpBacktest'
import type { StrategySpec } from './types'

export type CheckPart = {
  startT: number
  endT: number
  totalReturnPct: number
  buyHoldReturnPct: number
  maxDrawdownPct: number
  trades: number
  perTradePct: number | null // the average trade, in % of the account
}

export type CheckSetting = { label: string; values: number[]; now: number }

/** `flag` is up when the finding speaks against the result; `read` says it in a sentence. */
type Finding = { flag: boolean; read: string }

export type StrategyCheck = {
  startT: number
  endT: number
  bars: number
  trades: number
  totalReturnPct: number
  buyHoldReturnPct: number
  leverage: number // 0: no exchange rules
  verdict: 'none' | 'few' | 'lost' | 'luck' | 'unclear' | 'fragile' | 'passed'
  headline: string
  // null when the run gives nothing to check
  luck: (Finding & { runs: number; betterThanPct: number | null; medianPct: number; lowPct: number; highPct: number }) | null
  parts: (Finding & { earlier: CheckPart; later: CheckPart }) | null
  best: (Finding & { count: number; withoutPct: number }) | null
  nearby:
    | (Finding & {
        rows: CheckSetting | null
        cols: CheckSetting
        cells: { returnPct: number | null; trades: number }[][] // by row, then column
        tried: number
        gained: number
        medianPct: number
      })
    | null
  costs: (Finding & { returnPct: number }) | null
  notes: string[]
}

/** `endT` is the last bar of the run on screen, so the answer is about that run. */
export const checkRun = (spec: StrategySpec, endT: number | undefined, perp: PerpOptions | null, signal?: AbortSignal) =>
  request<{ check: StrategyCheck }>('POST', '/api/strategies/check', { spec, ...(endT ? { endT } : {}), ...(perp ? { perp } : {}) }, signal).then((r) => r.check)

/** Where the values of a luck check sit on a line from the lowest to the highest, each 0..100. */
export function luckLine(low: number, high: number, median: number, result: number) {
  const lo = Math.min(low, result, 0)
  const span = Math.max(high, result, 0) - lo || 1
  const at = (x: number) => Math.min(Math.max(((x - lo) / span) * 100, 0), 100)
  return { low: at(low), high: at(high), median: at(median), result: at(result), zero: at(0) }
}
