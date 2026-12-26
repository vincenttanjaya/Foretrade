// The user's own trading rules, the position sizer and the pre-trade check (contract "My rules"): the API calls, and what
// the pages need to say about them. The rules themselves are held on the server.
import { request } from './api'
import type { Side } from './types'
import type { LiveVenue } from './live'

export type RuleKey =
  | 'dayLoss'
  | 'weekLoss'
  | 'coolDown'
  | 'stopRequired'
  | 'riskPerTrade'
  | 'openRisk'
  | 'totalLeverage'
  | 'positionLeverage'
  | 'positions'
  | 'correlated'
  | 'earnings'
  | 'rewardRisk'
export type RuleMode = 'remind' | 'stop'
export type Rule = { key: RuleKey; mode: RuleMode; value: number; unit: 'pct' | 'usd'; losses: number }
export type RuleSettings = {
  timeZone: string // '' until the user has picked one
  nextTimeZone: { timeZone: string; at: string } | null
  rules: Rule[]
  pending: { key: RuleKey; rule: Rule | null; at: string }[]
  suggested: Rule[]
}

export type LossPeriod = { endsAt: string; pnl: number | null; pnlPct: number | null; limitUsd: number | null; mode: RuleMode | ''; hit: boolean; reachedAt: string | null /* the limit was reached then, whatever came after */ }
export type PlanToday = {
  timeZone: string
  rules: number
  equity: number
  day: LossPeriod
  week: LossPeriod
  openRiskUsd: number
  openRiskPct: number | null
  unstopped: string[]
  leverage: number
  positions: number
  losingStreak: number
  coolDownUntil: string | null
}

export type CheckLine = { key: string; level: 'ok' | 'careful' | 'blocked' | 'unknown'; tick: boolean; text: string }
export type OrderCheck = { level: 'ok' | 'careful' | 'blocked'; lines: CheckLine[]; rules: number; fits: boolean; price: number }
export type CheckRequest = {
  symbol: string
  side: Side
  notional: number
  price?: number // a limit order's
  stopLoss?: number
  takeProfit?: number
  leverage?: number
}

export type SizeRequest = {
  symbol: string
  side: Side
  riskPct: number
  entry?: number
  stopLoss?: number
  leverage?: number
  equity?: number // another account's: then feePct and margin count
  feePct?: number
  margin?: 'isolated' | 'shared'
}
export type SizedPosition = {
  qty: number
  notional: number
  riskUsd: number
  costs: number
  stopPct: number
  leverage: number
  margin: number
  fits: boolean
  liquidated: boolean
  liquidation: number | null
  warning: string
}
export type StopIdea = { ranges: number; price: number; pct: number }
export type SizeAnswer = { equity: number; entry: number; size: SizedPosition | null; range: { usd: number; pct: number } | null; stops: StopIdea[] }

export type Override = { tradeId: string; symbol: string; side: Side; key: RuleKey; text: string; ticked: boolean; at: string; pnl: number | null }
export type Overrides = { days: number; overrides: Override[]; worst: { trades: number; broke: number } }

/** What a day or week of a real account came to; `pnl` null = not known, and `note` says why or what is left out. */
export type RealResult = { pnl: number | null; estimated: boolean; note: string }
export type Finding = { key: RuleKey; mode: RuleMode; level: 'ok' | 'broken' | 'unknown'; text: string }
export type RealRulesAccount = {
  id: string
  name: string
  venue: LiveVenue
  syncedAt: string | null
  unread: string // why no rule could be held against it, else ''
  day: RealResult
  week: RealResult
  findings: Finding[]
}
export type RealRules = { timeZone: string; rules: number; accounts: RealRulesAccount[] }

export const plan = {
  rules: (signal?: AbortSignal) => request<RuleSettings>('GET', '/api/plan/rules', undefined, signal),
  saveRules: (timeZone: string, rules: Rule[]) => request<RuleSettings>('PUT', '/api/plan/rules', { timeZone, rules }),
  today: (signal?: AbortSignal) => request<PlanToday>('GET', '/api/plan/today', undefined, signal),
  real: (signal?: AbortSignal) => request<RealRules>('GET', '/api/plan/real', undefined, signal),
  check: (order: CheckRequest, signal?: AbortSignal) => request<OrderCheck>('POST', '/api/plan/check', order, signal),
  size: (req: SizeRequest, signal?: AbortSignal) => request<SizeAnswer>('POST', '/api/plan/size', req, signal),
  overrides: (days: number, signal?: AbortSignal) => request<Overrides>('GET', `/api/plan/overrides?days=${days}`, undefined, signal),
}

/** What a rule is called, what it does, and the number it takes (`unit` after the field; none: no number). */
export const RULES: Record<RuleKey, { name: string; about: string; unit?: string; min?: number; max?: number; whole?: boolean }> = {
  dayLoss: { name: 'Daily loss limit', about: 'Nothing new once the account is down this much today, open positions included. Once reached, it stays reached until your next day.', unit: '%', min: 0.1, max: 100 },
  weekLoss: { name: 'Weekly loss limit', about: 'The same, counted from Monday. Once reached, it stays reached until the next Monday.', unit: '%', min: 0.1, max: 100 },
  coolDown: { name: 'Cool-down after losses', about: 'A break after losing trades in a row, before the next one is about winning it back.', unit: 'minutes', min: 1, max: 10_080, whole: true },
  stopRequired: { name: 'Always a stop', about: 'Every position has a stop loss.' },
  riskPerTrade: { name: 'Risk per trade', about: 'The share of your equity one position loses when its stop is hit, fees included.', unit: '%', min: 0.05, max: 100 },
  openRisk: { name: 'Total open risk', about: 'What you lose if every position goes to its stop at once.', unit: '%', min: 0.1, max: 100 },
  totalLeverage: { name: 'Total leverage', about: 'The value of all your positions against your equity.', unit: '×', min: 0.1, max: 125 },
  positionLeverage: { name: 'Leverage per position', about: 'The leverage you set on one position.', unit: '×', min: 1, max: 125, whole: true },
  positions: { name: 'Open positions', about: 'How many you hold at once.', unit: 'at most', min: 1, max: 100, whole: true },
  correlated: { name: 'Names that move together', about: 'The value of positions whose daily moves follow each other, as a share of your equity.', unit: '%', min: 1, max: 12_500 },
  earnings: { name: 'Before earnings', about: 'Nothing new in a company this close to its report.', unit: 'hours', min: 1, max: 336, whole: true },
  rewardRisk: { name: 'Reward to risk', about: 'The target pays at least this much for each 1 you risk.', unit: 'to 1', min: 0.1, max: 20 },
}
export const RULE_KEYS = Object.keys(RULES) as RuleKey[]

export const isLossLimit = (key: RuleKey) => key === 'dayLoss' || key === 'weekLoss'

/** Whether a change counts only from tomorrow, as the server decides it (loosening waits). `undefined` = off. */
export function waits(now: Rule | undefined, next: Rule | undefined): boolean {
  if (!now || (now.mode !== 'stop' && !isLossLimit(now.key))) return false
  if (!next || (now.mode === 'stop' && next.mode !== 'stop') || now.unit !== next.unit || next.losses > now.losses) return true
  const lowerIsLooser = now.key === 'earnings' || now.key === 'coolDown' || now.key === 'rewardRisk'
  return lowerIsLooser ? next.value < now.value : next.value > now.value
}

export const sameRule = (a: Rule | undefined, b: Rule | undefined) =>
  a === b || (!!a && !!b && a.mode === b.mode && a.value === b.value && a.unit === b.unit && a.losses === b.losses)

/** What the user last asked of a rule: a change that waits, else the rule in force. `undefined` = off. */
export function wished(s: RuleSettings, key: RuleKey): Rule | undefined {
  const waiting = s.pending.find((p) => p.key === key)
  return waiting ? (waiting.rule ?? undefined) : s.rules.find((r) => r.key === key)
}

/** The time zone the user's days are counted in: the one picked last, else this device's. */
export const wishedZone = (s: RuleSettings) => s.nextTimeZone?.timeZone ?? s.timeZone
export const browserZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'

/** "3%", "$300", "10×", "60 minutes after 3 losses", "1.5 to 1", "on". */
export function ruleValue(r: Rule): string {
  if (r.key === 'stopRequired') return 'on'
  const n = r.value.toLocaleString('en-US', { maximumFractionDigits: 2 })
  if (r.unit === 'usd') return `$${n}`
  if (r.key === 'positions') return n
  if (r.key === 'coolDown') return `${n} minutes after ${r.losses} ${r.losses === 1 ? 'loss' : 'losses'}`
  const unit = RULES[r.key].unit
  return unit === '%' || unit === '×' ? n + unit : `${n} ${unit}`
}

/** Why a rule as typed can't be saved, or ''. */
export function ruleError(r: Rule): string {
  const { min, max, whole } = RULES[r.key]
  if (min == null || max == null) return ''
  const hi = r.unit === 'usd' ? 1e9 : max
  if (!(r.value >= min && r.value <= hi) || (whole && !Number.isInteger(r.value)))
    return `Enter ${whole ? 'a whole number' : 'a number'} from ${min.toLocaleString('en-US')} to ${hi.toLocaleString('en-US')}.`
  if (r.key === 'coolDown' && !(Number.isInteger(r.losses) && r.losses >= 1 && r.losses <= 20)) return 'Start it after 1 to 20 losses in a row.'
  return ''
}
