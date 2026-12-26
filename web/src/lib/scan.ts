// One strategy's rules read over a group of markets (contract "Scan a strategy").
import { get, qs, request } from './api'
import type { StrategySignal } from './types'

export type ScanGroup = 'us' | 'asia' | 'crypto' | 'mine'

export type ScanRow = StrategySignal & {
  symbol: string
  name: string
  price: number // the last closed bar's close
  movePct: number | null // how far price went the signal's way since; null when flat or given on the last bar
  totalReturnPct: number // the same rules on this market's past, no leverage
  buyHoldReturnPct: number
  maxDrawdownPct: number
  winRatePct: number | null
  trades: number
  shortSample: boolean
  betterThanPct?: number | null // of the same trades at random dates; null when they are too few to tell, absent in older scans
  watching: boolean // the user hears when this one changes
}

/** What luck alone gives the best of a scan's markets. */
export type ScanChance = {
  runs: number
  markets: number // with enough trades to say something
  bestPct: number // the best market at random dates: the middle of the runs
  highPct: number // and what one run in twenty was above
  topPct: number // the best market under the rules
  standOut: string[] // did better than luck gives the best of that many
}

export type StrategyScan = {
  id: string
  strategyId: string
  name: string
  interval: string
  group: ScanGroup
  status: 'running' | 'done' | 'stopped' // stopped: by the user, or interrupted; what was read stays
  total: number
  rows: ScanRow[] // long, short, then flat; the newest signal first
  failed: { symbol: string; reason: string }[]
  chance?: ScanChance | null // null while it runs, and with too few trades to tell
  read: string[] // plain sentences, empty while it runs
  createdAt: string
  finishedAt: string | null
}

const at = (id: string) => `/api/strategy-scans/${encodeURIComponent(id)}`
const followAt = (strategyId: string, symbol: string) => `/api/strategies/${encodeURIComponent(strategyId)}/watch${qs({ symbol })}`

export const scans = {
  start: (strategyId: string, group: ScanGroup) => request<{ scan: StrategyScan }>('POST', '/api/strategy-scans', { strategyId, group }).then((r) => r.scan),
  get: (id: string, signal?: AbortSignal) => get<{ scan: StrategyScan }>(at(id), signal).then((r) => r.scan),
  /** The newest of this strategy, or null. */
  latest: (strategyId: string, signal?: AbortSignal) => get<{ scan: StrategyScan | null }>(`/api/strategy-scans${qs({ strategyId })}`, signal).then((r) => r.scan),
  stop: (id: string) => request<void>('DELETE', at(id)),
  /** Hear when these rules change side on `symbol`, whichever market they were written for. */
  follow: (strategyId: string, symbol: string) => request<{ watching: true; signal: StrategySignal }>('PUT', followAt(strategyId, symbol)),
  unfollow: (strategyId: string, symbol: string) => request<void>('DELETE', followAt(strategyId, symbol)),
}
