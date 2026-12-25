// The user's own levels on the chart (entry, stop, target, liquidation, alerts, orders, the ticket's) and what moving one
// does to them. Prices here are USD, as the account and the ticket are; checked by levels.test.ts.
import { fmtPct, fmtPrice, fmtUsd } from '../../../lib/format'
import type { Alert, Plan, Position, Side as OrderSide } from '../../../lib/types'
import type { Side } from './geometry'

/** A horizontal level drawn on the chart; `color` is a CSS variable name such as '--up'. */
export type ChartLine = {
  price: number // USD; NaN for a level that is not set, which is listed but not drawn
  title: string
  color: string
  dotted?: boolean
  id?: string // with one, the level can be hidden, and moved when `drag`
  drag?: boolean
  removable?: boolean
  /** Always inside the autoscaled range; without it, only while it is within one more height of the bars. */
  far?: boolean
}

export type LevelKind = 'stop' | 'target' | 'ticket-stop' | 'ticket-target' | 'ticket-entry' | 'alert' | 'order'
export type Level = ChartLine & { id: string; kind?: LevelKind; alert?: Alert }

/** The order being typed, as the ticket reads it. */
export type TicketDraft = {
  side: OrderSide
  entry: number | null // a limit order's trigger; null at market
  stop: number | null
  take: number | null
  notional: number // USD; 0 until an amount is typed
  leverage: number
  liquidation: number | null // of the position it leaves; null when it opens none, or nothing is typed
}

export type Holdings = {
  symbol: string // as the texts name it
  price: number | undefined // the live price
  position?: Position
  leverage: number // of the position when there is one, else the ticket's
  alerts: Alert[] // this symbol's active price alerts and limit orders
  ticket: TicketDraft | null
  plan: Plan | null
  /** A listing priced in another currency: that one, and USD per unit of it. Its alerts are set in it. */
  local?: { currency: string; fx: number } | null
  show?: (usd: number) => string // in the chart's currency
}

const usdOf = (a: Alert, local: Holdings['local']) => (a.currency && a.currency !== 'USD' ? (local?.currency === a.currency ? a.price! * local.fx : Number.NaN) : a.price!)

export function buildLevels(h: Holdings): Level[] {
  const { position: pos, ticket, plan } = h
  const out: Level[] = []
  // A neutral plan still carries the setup to wait for: draw it dotted, so it reads as a wait, not a trade.
  if (plan) {
    const wait = plan.direction === 'neutral'
    out.push(
      { id: 'plan-entry', price: plan.entry, title: wait ? 'Entry (wait)' : 'Entry', color: '--accent', dotted: wait },
      // "Use this plan" puts its stop and target on the ticket, where they can be moved: one line for each, not two.
      ...(ticket?.stop === plan.stopLoss ? [] : [{ id: 'plan-stop', price: plan.stopLoss, title: 'Stop', color: '--down', dotted: wait }]),
      ...(ticket?.take === plan.takeProfit ? [] : [{ id: 'plan-target', price: plan.takeProfit, title: 'Target', color: '--up', dotted: wait }]),
    )
  }
  if (pos) {
    out.push({ id: 'avg', price: pos.avgPrice, title: `Avg ${pos.qty > 0 ? 'long' : 'short'}`, color: '--text', dotted: true })
    if (pos.perp?.liquidationPrice) out.push({ id: 'liq', price: pos.perp.liquidationPrice, title: 'Liquidation', color: '--down', dotted: true, far: true })
    out.push(
      { id: 'stop', kind: 'stop', price: pos.stopLoss ?? Number.NaN, title: 'Stop', color: '--down', drag: true, removable: true },
      { id: 'target', kind: 'target', price: pos.takeProfit ?? Number.NaN, title: 'Target', color: '--up', drag: true, removable: true },
    )
  }
  if (ticket) {
    const own = pos ? 'Ticket ' : '' // beside a position's own stop, say whose this one is
    const name = (s: string) => (own ? own + s.toLowerCase() : s)
    if (ticket.entry) out.push({ id: 'ticket-entry', kind: 'ticket-entry', price: ticket.entry, title: `Limit ${ticket.side}`, color: '--accent', drag: true })
    if (ticket.stop) out.push({ id: 'ticket-stop', kind: 'ticket-stop', price: ticket.stop, title: name('Stop'), color: '--down', drag: true, removable: true })
    if (ticket.take) out.push({ id: 'ticket-target', kind: 'ticket-target', price: ticket.take, title: name('Target'), color: '--up', drag: true, removable: true })
    if (ticket.liquidation) out.push({ id: 'ticket-liq', price: ticket.liquidation, title: 'Est. liquidation', color: '--down', dotted: true, far: true })
  }
  for (const a of h.alerts) {
    if (a.price == null) continue
    const order = a.action === 'buy' || a.action === 'sell'
    out.push({
      id: `alert:${a.id}`, kind: order ? 'order' : 'alert', alert: a, price: usdOf(a, h.local), drag: true, removable: true, far: true,
      title: order ? `${a.action === 'buy' ? 'Buy' : 'Sell'} ${fmtUsd(a.notional, { compact: true, decimals: 0 })}` : 'Alert',
      color: order ? (a.action === 'buy' ? '--up' : '--down') : '--accent',
    })
  }
  return out
}

/** A level's place in the queue for a label when there are more than fit: a stop never gives way to an old alert. */
export const rankOf = (l: Level, price: number | undefined) => {
  const near = price ? Math.min(Math.abs(l.price / price - 1), 0.99) : 0.5
  return (['stop', 'target', 'ticket-stop', 'ticket-target', 'ticket-entry', 'order', 'alert'] as const).indexOf(l.kind ?? 'alert') + near
}

export type Effect = {
  pct: number | null // from the live price
  short: string // for the label beside the line: "−$340"
  long: string // in full: "risk $340 (48% of its margin)"
  problem?: string // why it can't be set there
  warning?: string
}

const money = (x: number) => fmtUsd(Math.abs(x), { decimals: Math.abs(x) >= 100 ? 0 : 2 })

/** What level `l` at `price` does: the money at a stop or target, the distance of an alert, and what stands in the way. */
export function effectOf(l: Pick<Level, 'kind' | 'alert'>, price: number, h: Holdings): Effect {
  const mark = h.price
  const show = h.show ?? fmtPrice
  const pct = mark ? (price / mark - 1) * 100 : null
  const ticket = l.kind === 'ticket-stop' || l.kind === 'ticket-target' || l.kind === 'ticket-entry'
  const isStop = l.kind === 'stop' || l.kind === 'ticket-stop'
  if (isStop || l.kind === 'target' || l.kind === 'ticket-target') {
    const long = ticket ? h.ticket?.side !== 'sell' : (h.position?.qty ?? 0) > 0
    const entry = ticket ? (h.ticket?.entry ?? mark) : h.position?.avgPrice
    const qty = ticket ? (h.ticket?.notional ?? 0) / (entry || 1) : Math.abs(h.position?.qty ?? 0)
    const now = ticket ? entry : mark // a limit order's stop is measured from where it fills
    const side: Side = long ? 'long' : 'short'
    const e: Effect = { pct, short: '', long: '' }
    const below = isStop === long // a long's stop and a short's target sit under the price
    if (now && (below ? price >= now : price <= now)) e.problem = `For a ${side}, the ${isStop ? 'stop' : 'target'} must be ${below ? 'below' : 'above'} ${ticket && h.ticket?.entry ? 'the entry' : 'the price'} (${show(now)}).`
    const liq = ticket ? h.ticket?.liquidation : h.position?.perp?.liquidationPrice
    if (isStop && liq && (long ? price <= liq : price >= liq)) e.warning = `The account is liquidated first, at ${show(liq)}: a stop here would never fill.`
    if (!(qty > 0) || !entry) return { ...e, long: ticket ? 'Type an amount to see the money at risk.' : '' }
    const pnl = (price - entry) * qty * (long ? 1 : -1)
    const share = h.leverage > 1 ? ` (${fmtPct((Math.abs(pnl) / ((qty * entry) / h.leverage)) * 100, { decimals: 0 })} of its margin)` : ''
    const word = isStop ? (pnl < 0 ? 'risk ' : 'locks in ') : pnl < 0 ? 'loses ' : 'gain '
    return { ...e, short: `${pnl < 0 ? '−' : '+'}${money(pnl)}`, long: `${word}${money(pnl)}${share}` }
  }
  const above = mark != null && price > mark
  if (l.kind === 'order' || l.kind === 'ticket-entry') {
    const op = l.alert?.op
    const e: Effect = { pct, short: '', long: `fills at market once ${h.symbol} trades ${above ? 'up' : 'down'} there` }
    if (op && mark && (op === 'above') !== above) e.problem = `${h.symbol} is already ${op} that. Cancel the order to trade at the price now.`
    return e
  }
  return { pct, short: '', long: `tells you when ${h.symbol} ${above ? 'rises' : 'falls'} there` }
}

/** The one question before a level moves: "Move stop to $171.20, risk $340?" */
export function question(l: Level, price: string, effect: Effect) {
  const name = l.kind === 'order' ? `the limit ${l.alert?.action}` : l.kind === 'alert' ? 'the alert' : l.title.toLowerCase()
  const verb = Number.isFinite(l.price) ? 'Move' : 'Set'
  const at = verb === 'Move' ? 'to' : 'at'
  return `${verb} ${name} ${at} ${price}${effect.short ? `, ${effect.long.replace(/ \(.*/, '')}` : ''}?`
}

/** What a hidden level is remembered by: an alert by its own id, the rest by symbol, so hiding BTC's stop hides no other. */
export const hideKey = (symbol: string, id: string) => (id.startsWith('alert:') ? id : `${symbol}:${id}`)
