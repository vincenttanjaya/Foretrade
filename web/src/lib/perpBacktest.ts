// Backtests under perp exchange rules (contract "Leveraged backtests"): leverage, margin, funding and liquidation.
import { request } from './api'
import type { BacktestResult, OptimizeResult, StrategySpec } from './types'

/** What to run it with. Whatever is left out takes the default beside it. */
export type PerpOptions = {
  leverage: number // whole; above the contract's cap it is lowered to it
  marginPct?: number // % of the account posted per trade: the spec's positionPct
  mode?: 'isolated' | 'cross' // isolated
  feePct?: number // taker, per side: the venue's
  slippageBps?: number // per fill: 2
  fundingPct?: number // per 8 hours, for the hours without a settled rate: the settled ones' average, else the venue's base rate
  accountUsd?: number // decides the margin tier: 10,000
}

export type LeverageLevel = {
  leverage: number
  allowed: boolean // false: above the contract's cap, every figure 0
  totalReturnPct: number
  worstDrawdownPct: number
  liquidations: number
  trades: number
  fundingPct: number
  feesPct: number
  holdReturnPct: number // buying at the start with the same margin and leverage, and holding
  holdLiquidated: boolean
}

export type PerpReport = {
  leverage: number
  maxLeverage: number
  marginPct: number
  mode: 'isolated' | 'cross'
  feePct: number
  slippageBps: number
  accountUsd: number
  venue: string
  termsListed: boolean // false: the venue has no such contract, its terms for large US stocks stand in
  termsAsOf: string
  liquidationMovePct: number // against a new long; 0 = never liquidated
  liquidations: number
  fundingPct: number // net, % of the starting account; < 0 = paid
  feesPct: number
  worstDrawdownPct: number // counts the lows inside bars, which metrics.maxDrawdownPct does not
  endUsd: number
  funding: { settledPct: number; sources: string[]; assumedRatePct: number; assumedFrom: 'yours' | 'average' | 'base' }
  levels: LeverageLevel[]
  read: string[]
  notes: string[]
}

export type PerpBacktest = BacktestResult & { perp: PerpReport }

export const perpBacktest = (spec: StrategySpec, perp: PerpOptions) => request<PerpBacktest>('POST', '/api/strategies/backtest', { spec, perp })

/** The optimizer's stop × target grid under the same rules; its maxDrawdownPct counts the lows inside bars. */
export const optimizePerp = (spec: StrategySpec, perp: PerpOptions) => request<OptimizeResult>('POST', '/api/strategies/optimize', { spec, perp })

export type PerpForm = { margin: string; mode: 'isolated' | 'cross'; fee: string; slippage: string; funding: string; account: string }
export const BLANK_FORM: PerpForm = { margin: '', mode: 'isolated', fee: '', slippage: '', funding: '', account: '' }

const LIMITS = {
  margin: { key: 'marginPct', lo: 1, hi: 100, text: '1 to 100' },
  fee: { key: 'feePct', lo: 0, hi: 1, text: '0 to 1' },
  slippage: { key: 'slippageBps', lo: 0, hi: 200, text: '0 to 200' },
  funding: { key: 'fundingPct', lo: -2, hi: 2, text: '-2 to 2' },
  account: { key: 'accountUsd', lo: 100, hi: 10_000_000, text: '100 to 10,000,000' },
} as const
export type PerpField = keyof typeof LIMITS

/** The form as options, or what is wrong with it by field. An empty field is left to its default. */
export function readForm(leverage: number, form: PerpForm): { options: PerpOptions | null; errors: Partial<Record<PerpField, string>> } {
  const options: PerpOptions = { leverage, mode: form.mode }
  const errors: Partial<Record<PerpField, string>> = {}
  for (const field of Object.keys(LIMITS) as PerpField[]) {
    const { key, lo, hi, text } = LIMITS[field]
    const typed = form[field].replace(/[,\s$%]/g, '')
    if (!typed) continue
    const x = Number(typed)
    if (!Number.isFinite(x) || x < lo || x > hi) errors[field] = `Enter ${text}.`
    else options[key] = x
  }
  return { options: Object.keys(errors).length ? null : options, errors }
}
