// The agent's cards about the user's own desk (contract "Agent chat"): exits, a close, a watchlist entry, a rule, a
// journal note, and the holding plan. Every change is sent from here, by the button on its card and by nothing else.
import { ApiError } from './api'
import { exitsApi, type ExitPlan, type SeenExits } from './exits'
import type { HoldMode, HoldSide } from './hold'
import { journal, type Account, type Note, type NotePatch } from './journal'
import { browserZone, plan, RULE_KEYS, sameRule, wished, wishedZone, type Rule, type RuleKey, type RuleSettings } from './plan'
import type { Portfolio, Trade } from './types'
import { watch, type WatchSeen } from './watch'

export type HoldPlanCardData = {
  symbol: string
  side: HoldSide
  days: number
  money: number
  leverage: number
  exposure: number | null // null: all the money carries at that leverage
  mode: HoldMode
  target: number | null
  wrong: number | null
  price: number
  priceLive: boolean
  answer: string
  known: boolean // false: too little history, so the shares mean nothing
  liquidatedPct: number
  lowPct: number
  highPct: number
  separate: number
  thin: boolean
  safeLeverage: number | null
  ticket: { notional: number; leverage: number; stop: number | null; take: number | null } | null
}
export type ExitLevels = SeenExits
export type ExitsCardData = {
  symbol: string
  side: HoldSide
  qty: number // signed
  markPrice: number
  avgPrice: number
  current: ExitLevels
  after: ExitLevels
  plan: ExitPlan
  set: { stopLoss?: number | null; takeProfit?: number | null }
  rationale: string
}
export type CloseCardData = {
  proposalId: string
  symbol: string
  side: HoldSide
  qty: number // signed, held when the card was made
  pct: number
  markPrice: number
  value: number
  pnl: number // an estimate
  rationale: string
  status: 'open' | 'filled'
  trade: Trade | null
}
export type WatchCardData = {
  listId: string
  listName: string
  symbol: string
  name: string
  note: string | null // null: left as it is
  target: number | null
  currency: string
  listed: boolean
  was?: WatchSeen // the entry when the card was made; absent on a card stored before cards kept it
}
export type RuleCardData = { key: RuleKey; current: Rule | null; asked?: Rule | null /* what was asked for last: a change that waits, else current; absent on older cards */; proposed: Rule | null; waitsTo: string | null; rationale: string }
export type NoteCardData = {
  tradeId: string
  account: Account
  symbol: string
  side: HoldSide
  openedAt: string
  pnl: number | null
  before: NotePatch
  patch: NotePatch
  added: string
}

export type DeskCard =
  | { type: 'hold_plan'; data: HoldPlanCardData }
  | { type: 'exits'; data: ExitsCardData }
  | { type: 'close'; data: CloseCardData }
  | { type: 'watch'; data: WatchCardData }
  | { type: 'rule'; data: RuleCardData }
  | { type: 'journal_note'; data: NoteCardData }

/** What a card was made for is no longer so: nothing was sent. */
const stale = (message: string) => new ApiError(409, 'conflict', message)

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)

/** Sends the card's exits, for the position it showed: the API refuses them on another size, or over exits set since. */
export const sendExits = (d: ExitsCardData) => exitsApi.set(d.symbol, { ...d.plan, ...d.set, expectQty: d.qty, expect: d.current })

/** Closes the part of the position the card showed. `held` is the position now: a share of another size is another trade. */
export function sendClose(d: CloseCardData, portfolio: Portfolio | null) {
  const held = portfolio?.positions.find((p) => p.symbol === d.symbol)?.qty
  if (portfolio && (held == null || Math.abs(held - d.qty) > 1e-6 * Math.abs(d.qty))) throw stale('This position changed after the card was made. Ask again for a fresh one.')
  return exitsApi.closePart({ symbol: d.symbol, pct: d.pct, proposalId: d.proposalId, expectQty: d.qty })
}

/** Puts the card's market on the list, or changes it there, while the entry is as the card showed it: a newer note or target is never lost. */
export async function sendWatch(d: WatchCardData) {
  const expect = d.was ?? (d.listed ? null : { listed: false, note: '', target: null })
  if (!expect) throw stale('This card is too old to check against your list. Ask again for a fresh one.')
  return watch.put(d.listId, d.symbol, { ...(d.note != null && { note: d.note }), ...(d.target != null && { target: d.target }), expect })
}

/** Saves the user's rules with the card's one changed. The others go back as they are: the API takes the whole list. */
export async function sendRule(d: RuleCardData): Promise<RuleSettings> {
  const now = await plan.rules()
  const next = d.proposed ?? undefined
  if (sameRule(wished(now, d.key), next)) return now
  const asked = d.asked === undefined ? d.current : d.asked
  if (!sameRule(now.rules.find((r) => r.key === d.key), d.current ?? undefined) || !sameRule(wished(now, d.key), asked ?? undefined)) throw stale('This rule changed after the card was made. Ask again for a fresh one.')
  const rules = RULE_KEYS.flatMap((key) => (key === d.key ? next : wished(now, key)) ?? [])
  return plan.saveRules(wishedZone(now) || browserZone(), rules)
}

/** Writes the card's note, unless what it was to be added to has changed: a note typed since is never lost. */
export async function sendNote(d: NoteCardData) {
  const { trade } = await journal.trade(d.tradeId)
  const blank = { mistakes: [] as string[] }
  const field = (key: string) => trade.note?.[key as keyof Note] ?? blank[key as 'mistakes'] ?? ''
  const keys = Object.keys(d.patch) as (keyof NotePatch)[]
  if (keys.every((k) => same(field(k), d.patch[k]))) return
  if (!keys.every((k) => same(field(k), d.before[k]))) throw stale('This note changed after the card was made. Ask again for a fresh one.')
  await journal.note(d.tradeId, d.patch)
}
