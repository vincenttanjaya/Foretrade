// Position exits (contract "Exits and staged entries"): the client, its types, and what the exits form makes of what is
// typed. Pure but for the client; checked by exits.test.ts. The API checks everything again under the account lock.
import { request } from './api'
import { fmtDate, fmtPct, fmtPrice, fmtQty } from './format'
import type { Alert, AlertRequest, Portfolio, Position, Side, Trade } from './types'

export type TrailInterval = '1h' | '4h' | '1d'
/** The exits an order or an edit asks for. A target has a price, or `r` times the distance from the entry to the stop. */
export type ExitPlan = {
  targets?: { price?: number; r?: number; sharePct: number }[]
  breakEven?: boolean
  trail?: { pct?: number; atr?: number; interval?: TrailInterval; armPct?: number; distance?: number }
}
/** Position.exits. */
export type PositionExits = {
  targets: { n: number; price: number; sharePct: number; qty: number; pnl: number; filledAt: string | null; fillPrice: number | null }[]
  breakEven: { price: number; done: boolean } | null
  trail: {
    pct: number // 0 for an ATR trail
    atr: number
    interval: string
    distance: number // USD, from the best price
    armPct: number
    armPrice: number | null
    best: number | null
    armed: boolean
  } | null
  stopKind: 'fixed' | 'trail' | 'break_even' | ''
}
/** Alert.group: the orders one was placed with. */
export type OrderGroup = { id: string; kind: 'oco' | 'staged'; step: number; size: number }

/** A position built in `steps` from a first price to a last one (a short: up). */
export type StagedPlan = {
  symbol: string
  side: Side
  from?: number // not with `now`
  to: number
  steps: number // 2..10
  notional: number // USD, all steps together
  weighting?: 'equal' | 'rising'
  now?: boolean // the first step at market
  leverage?: number
  stopLoss?: number
  takeProfit?: number
  exits?: ExitPlan
}
export type StagedPreview = {
  symbol: string
  side: Side
  mark: number
  steps: {
    n: number
    price: number
    notional: number
    now: boolean
    status: 'ok' | 'no_margin' | 'liquidated'
    qty: number // the position after the step, with any part already held
    avgPrice: number
    value: number
    margin: number | null // perp accounts, as the two below
    marginRatioPct: number | null
    liquidationPrice: number | null
  }[]
  stopPnl: number | null // at the stop with every step filled
  stopPnlPct: number | null // of the equity now
  warnings: string[]
  exits: ExitPlan | null
}

const pos = (symbol: string) => `/api/portfolio/positions/${encodeURIComponent(symbol)}`

/** What hung on a position when a change was drafted: the API refuses the change once the user has set something else. */
export type SeenExits = { stopLoss: number | null; takeProfit: number | null; exits: PositionExits | null }

export const exitsApi = {
  /** Part of a position at market; `proposalId` makes it safe to send again. */
  closePart: (body: { symbol: string; pct?: number; qty?: number; proposalId?: string; expectQty?: number }) =>
    request<{ trade: Trade; portfolio: Portfolio }>('POST', '/api/portfolio/close', body),
  /** Replaces a position's exits. An absent stop or target keeps the position's; null clears it. */
  set: (symbol: string, body: ExitPlan & { stopLoss?: number | null; takeProfit?: number | null; expectQty?: number; expect?: SeenExits }) =>
    request<{ portfolio: Portfolio }>('PUT', `${pos(symbol)}/exits`, body),
  /** Two orders of which the first to fill cancels the other. */
  pair: (orders: [AlertRequest, AlertRequest]) => request<{ alerts: Alert[] }>('POST', '/api/alerts/oco', { orders }),
  previewSteps: (plan: StagedPlan, signal?: AbortSignal) => request<{ preview: StagedPreview }>('POST', '/api/alerts/staged/preview', plan, signal),
  placeSteps: (body: StagedPlan & Pick<AlertRequest, 'expiresAt' | 'note' | 'source' | 'proposalId' | 'sure'>) =>
    request<{ trade: Trade | null; alerts: Alert[]; preview: StagedPreview }>('POST', '/api/alerts/staged', body),
  cancelGroup: (groupId: string) => request<void>('DELETE', `/api/alerts/groups/${encodeURIComponent(groupId)}`),
}

// ── The exits form ──
export type TrailKind = 'off' | 'pct' | 'atr'
export type ExitDraft = {
  unit: 'price' | 'r'
  rows: { at: string; share: string }[]
  breakEven: boolean
  trail: TrailKind
  by: string // percent, or a multiple of the ATR
  interval: TrailInterval
  arm: string // percent of profit; '' = at once
}
export const NO_EXITS: ExitDraft = { unit: 'price', rows: [], breakEven: false, trail: 'off', by: '', interval: '1d', arm: '' }
export const MAX_TARGETS = 4

/** What the position under the form is, or will be once the order fills. */
export type ExitContext = {
  dir: 1 | -1 // long, short
  price: number // the targets must be past it: the mark, or a resting order's trigger
  entry: number // average entry
  stop: number | null
  qty: number // absolute; 0 when unknown
  feeRate: number
}
export type ExitRead = {
  plan: ExitPlan | undefined // undefined = nothing set, or not sendable yet
  rows: { price: number | null; qty: number; pnl: number; error?: string }[]
  rest: number // percent no target takes
  error?: string // the first thing to fix
}

const num = (s: string) => (s.trim() === '' ? NaN : Number(s))
const rounded = (n: number, to: number) => Number(n.toFixed(to))
/** Six significant digits: what a level computed for the user is rounded to. */
export const level = (p: number) => Number(p.toPrecision(6))

const SLIPPAGE = 0.0002 // of every simulated fill (contract "Paper trading")
/** What closing `qty` at `price` books, with the slippage and the fee of that fill. */
export function pnlAt(dir: number, qty: number, entry: number, price: number, feeRate: number) {
  const px = price * (1 - dir * SLIPPAGE)
  return dir * qty * (px - entry) - qty * px * feeRate
}

/** Reads the form: the plan to send, each target's estimate and the first mistake, by the rules the API applies. */
export function readExits(d: ExitDraft, c: ExitContext): ExitRead {
  const risk = c.stop != null && c.dir * (c.entry - c.stop) > 0 ? c.entry - c.stop : 0 // signed as the profit side is
  let total = 0
  const seen = new Set<number>()
  const rows = d.rows.map((row) => {
    const at = num(row.at), share = num(row.share)
    const price = !(at > 0) ? null : d.unit === 'price' ? at : risk ? c.entry + at * risk : null
    const qty = share > 0 ? (c.qty * Math.min(share, 100)) / 100 : 0
    const pnl = price == null ? 0 : pnlAt(c.dir, qty, c.entry, price, c.feeRate)
    let error: string | undefined
    if (d.unit === 'r' && !risk) error = 'R needs a stop on the losing side of your entry.'
    else if (!(at > 0)) error = d.unit === 'price' ? 'Enter a price.' : 'Enter a multiple, such as 2.'
    else if (price == null || !(price > 0) || c.dir * (price - c.price) <= 0) error = `Set this ${c.dir > 0 ? 'above' : 'below'} ${fmtPrice(c.price)}.`
    else if (!(share > 0 && share <= 100)) error = 'Enter a share from 1 to 100%.'
    else if (seen.has(price)) error = 'Another target has this price.'
    if (price != null) seen.add(price)
    if (share > 0) total += share
    return { price, qty, pnl, error }
  })
  const by = num(d.by), arm = d.arm.trim() === '' ? 0 : num(d.arm)
  let error = rows.find((r) => r.error)?.error
  if (!error && total > 100.1) error = `The targets add up to ${rounded(total, 1)}%. Keep them at 100% or less.`
  if (!error && d.trail === 'pct' && !(by >= 0.1 && by <= 50)) error = 'Trail by 0.1% to 50%.'
  if (!error && d.trail === 'atr' && !(by >= 0.1 && by <= 10)) error = 'Trail by 0.1 to 10 times the ATR.'
  if (!error && d.trail !== 'off' && !(arm >= 0 && arm <= 500)) error = 'Start the trail after 0% to 500% of profit.'
  const read = { rows, rest: Math.max(0, rounded(100 - total, 1)), error }
  if (error || (!d.rows.length && d.trail === 'off')) return { ...read, plan: undefined }
  const plan: ExitPlan = {}
  if (d.rows.length) {
    plan.targets = d.rows.map((row) => ({ [d.unit]: num(row.at), sharePct: num(row.share) }) as { sharePct: number })
    if (d.breakEven) plan.breakEven = true
  }
  if (d.trail !== 'off')
    plan.trail = { ...(d.trail === 'pct' ? { pct: by } : { atr: by, interval: d.interval }), ...(arm > 0 && { armPct: arm }) }
  return { ...read, plan }
}

/**
 * What a plan does to the order's stop and target, for the user's own rules: the average target by share, and the stop
 * a percent trail sets at once where it is the tighter one. As the server reads them (paper/exits.go: planTarget, advance).
 * ponytail: an ATR trail's distance is only known to the server, so the ticket still asks for a stop beside it.
 */
export function planLevels(read: ExitRead, c: ExitContext): { stop: number | null; take: number | null } {
  const targets = read.plan?.targets ?? [], trail = read.plan?.trail
  const share = targets.reduce((a, t) => a + t.sharePct, 0)
  const take = share > 0 ? targets.reduce((a, t, i) => a + (read.rows[i].price ?? 0) * t.sharePct, 0) / share : null
  const trailed = trail?.pct && !trail.armPct ? c.price * (1 - (c.dir * trail.pct) / 100) : null
  const stop = trailed != null && (c.stop == null || c.dir * (trailed - c.stop) > 0) ? trailed : c.stop
  return { stop, take }
}

/** A position's exits as the form shows them: the targets still to come, their shares of the position as it is now. */
export function draftOf(x: PositionExits | undefined): ExitDraft {
  if (!x) return NO_EXITS
  const open = x.targets.filter((t) => !t.filledAt)
  const left = 100 - x.targets.reduce((a, t) => a + (t.filledAt ? t.sharePct : 0), 0)
  let sum = 0
  const upTo = (share: number) => Math.min(100, rounded((share / left) * 100, 1))
  return {
    ...NO_EXITS,
    // Rounded on the running total, so that shares which add up to everything still do.
    rows: open.map((t) => ({ at: String(level(t.price)), share: String(rounded(upTo((sum += t.sharePct)) - upTo(sum - t.sharePct), 1)) })),
    breakEven: x.breakEven != null && !x.breakEven.done && open.length > 0,
    ...(x.trail && {
      trail: x.trail.pct > 0 ? ('pct' as const) : ('atr' as const),
      by: String(x.trail.pct || x.trail.atr),
      interval: (x.trail.interval || '1d') as TrailInterval,
      arm: x.trail.armPct ? String(x.trail.armPct) : '',
    }),
  }
}

/** Three equal steps to start from: 1, 2 and 3 times the risk with a stop to measure it, else 5, 10 and 20% away. */
export function ladderOf(d: ExitDraft, c: ExitContext): ExitDraft {
  const r = c.stop != null && c.dir * (c.entry - c.stop) > 0
  const shares = ['33.3', '33.3', '33.4']
  return {
    ...d,
    unit: r ? 'r' : 'price',
    rows: r ? shares.map((share, i) => ({ at: String(i + 1), share })) : [5, 10, 20].map((p, i) => ({ at: String(level(c.price * (1 + (c.dir * p) / 100))), share: shares[i] })),
    breakEven: true,
  }
}

export type Rung = { key: string; label: string; price: number; detail: string; pnl: number | null; filled?: boolean }

/** A position's exits from the stop up, each with what it closes and its estimated P&L. Empty without exits. */
export function rungsOf(p: Pick<Position, 'symbol' | 'qty' | 'avgPrice' | 'stopLoss' | 'takeProfit' | 'exits'>, feeRate: number): Rung[] {
  const x = p.exits
  if (!x) return []
  const pnl = (price: number, qty: number) => pnlAt(Math.sign(p.qty), qty, p.avgPrice, price, feeRate)
  const held = Math.abs(p.qty)
  const open = x.targets.filter((t) => !t.filledAt)
  const rungs: Rung[] = []
  const t = x.trail
  const waits = t && !t.armed && t.armPrice != null ? `${trailText(t)} starts at ${fmtPrice(t.armPrice)}` : ''
  if (p.stopLoss != null) {
    const detail = [
      x.stopKind === 'trail' && t ? `${trailText(t)}, best ${fmtPrice(t.best)}` : `closes ${open.length ? 'what is left' : 'everything'}`,
      waits,
      x.breakEven && !x.breakEven.done && `moves to ${fmtPrice(x.breakEven.price)} after target 1`,
    ]
    const label = x.stopKind === 'trail' ? 'Trailing stop' : x.stopKind === 'break_even' ? 'Break-even stop' : 'Stop'
    rungs.push({ key: 'stop', label, price: p.stopLoss, detail: detail.filter(Boolean).join(' · '), pnl: pnl(p.stopLoss, held) })
  } else if (waits) rungs.push({ key: 'stop', label: 'Trailing stop', price: t!.armPrice!, detail: waits, pnl: null })
  else if (x.breakEven && !x.breakEven.done)
    rungs.push({ key: 'stop', label: 'Break-even stop', price: x.breakEven.price, detail: 'set after target 1; no stop until then', pnl: null })
  for (const g of x.targets)
    rungs.push(
      g.filledAt
        ? { key: `t${g.n}`, label: `Target ${g.n}`, price: g.fillPrice ?? g.price, detail: `filled · ${fmtQty(g.qty)} ${p.symbol}`, pnl: g.pnl, filled: true }
        : { key: `t${g.n}`, label: `Target ${g.n}`, price: g.price, detail: `closes ${rounded((g.qty / held) * 100, 1)}% · ${fmtQty(g.qty)} ${p.symbol}`, pnl: g.pnl },
    )
  if (p.takeProfit != null) {
    const past = open.filter((g) => (p.qty > 0 ? g.price <= p.takeProfit! : g.price >= p.takeProfit!)).reduce((a, g) => a + g.qty, 0)
    const left = Math.max(0, held - past)
    if (left > held * 1e-6) rungs.push({ key: 'take', label: 'Take profit', price: p.takeProfit, detail: `closes ${left < held ? 'what is left' : 'everything'}`, pnl: pnl(p.takeProfit, left) })
  }
  return rungs
}

/** "3 targets · break-even after the first · 5% trail". */
export function planText(plan: ExitPlan | undefined) {
  if (!plan) return ''
  const n = plan.targets?.length ?? 0
  return [
    n > 0 && `${n} ${n === 1 ? 'target' : 'targets'}`,
    plan.breakEven && 'break-even after the first',
    plan.trail && trailText(plan.trail),
  ]
    .filter(Boolean)
    .join(' · ')
}

export const trailText = (t: { pct?: number; atr?: number; interval?: string }) =>
  t.pct ? `${rounded(t.pct, 2)}% trail` : `${rounded(t.atr ?? 0, 2)} × ATR trail${t.interval && t.interval !== '1d' ? ` (${t.interval})` : ''}`

/** What a resting order carries besides its price: its place in a group, its exits and when it ends. */
export const carriedText = (a: Pick<Alert, 'exits' | 'expiresAt' | 'group' | 'sure'>) =>
  [
    a.group && (a.group.kind === 'staged' ? `step ${a.group.step} of ${a.group.size}` : 'cancels its pair when it fills'),
    planText(a.exits),
    a.expiresAt && `until ${fmtDate(a.expiresAt, { time: true })}`,
    a.sure && `you said ${a.sure}%`,
  ]
    .filter(Boolean)
    .join(' · ')

/** Which way an order's position points once it fills. */
export const dirOf = (side: Side): 1 | -1 => (side === 'buy' ? 1 : -1)

/** "+4.2%" from `from` to `to`. */
export const away = (to: number, from: number) => (from > 0 ? fmtPct((to / from - 1) * 100, { sign: true, decimals: 1 }) : '')
