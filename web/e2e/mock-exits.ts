// The mock's position exits (contract "Exits and staged entries"): partial closes, targets, break-even and trails on a
// position, orders that carry them, pairs and staged entries. mock-api.ts keeps each lot's `exits` and mounts this once.
// Marks stand still here, so nothing fires by itself: POST /__e2e/look applies one pass at a price of the test's choosing.
import { randomUUID } from 'node:crypto'
import type { ExitPlan, PositionExits, StagedPlan, StagedPreview } from '../src/lib/exits'
import type { Alert, AlertRequest, OrderRequest, Portfolio, Position, Trade } from '../src/lib/types'

const SLIPPAGE = 0.0002
export type MockExits = { targets: { price: number; share: number; fill: { qty: number; pnl: number; at: string; price: number } | null }[]; breakEven: boolean; brokeEvenAt: number | null; trail: (NonNullable<ExitPlan['trail']> & { distance: number; best: number | null }) | null }
type Lot = { qty: number; avgPrice: number; stopLoss: number | null; takeProfit: number | null; exits?: MockExits }

const money = (n: number) => `$${n.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`
const breakEvenAt = (avg: number, dir: number, fee: number) => (dir > 0 ? (avg * (1 + fee)) / ((1 - SLIPPAGE) * (1 - fee)) : (avg * (1 - fee)) / ((1 + SLIPPAGE) * (1 + fee)))
const leftOf = (x: MockExits) => 100 - x.targets.reduce((a, t) => a + (t.fill ? t.share : 0), 0)
const armed = (t: NonNullable<MockExits['trail']>) => t.best != null

/** Position.exits. */
export function exitsView(l: Lot, fee: number): Pick<Position, 'exits'> {
  const x = l.exits
  if (!x) return {}
  const dir = Math.sign(l.qty)
  const targets = x.targets.map((t, i) => {
    if (t.fill) return { n: i + 1, price: t.price, sharePct: t.share, qty: t.fill.qty, pnl: t.fill.pnl, filledAt: t.fill.at, fillPrice: t.fill.price }
    const qty = (Math.abs(l.qty) * t.share) / leftOf(x), px = t.price * (1 - dir * SLIPPAGE)
    return { n: i + 1, price: t.price, sharePct: t.share, qty, pnl: dir * qty * (px - l.avgPrice) - qty * px * fee, filledAt: null, fillPrice: null }
  })
  const t = x.trail
  const trailed = t?.best != null && l.stopLoss != null && Math.abs(l.stopLoss - levelOf(t, dir)) < 1e-9 * l.stopLoss
  const exits: PositionExits = {
    targets,
    breakEven: x.breakEven ? { price: x.brokeEvenAt ?? breakEvenAt(l.avgPrice, dir, fee), done: x.brokeEvenAt != null } : null,
    trail: t && { pct: t.pct ?? 0, atr: t.atr ?? 0, interval: t.interval ?? '', distance: t.pct ? ((t.best ?? l.avgPrice) * t.pct) / 100 : t.distance, armPct: t.armPct ?? 0, armPrice: armed(t) ? null : l.avgPrice * (1 + (dir * (t.armPct ?? 0)) / 100), best: t.best, armed: armed(t) },
    stopKind: l.stopLoss == null ? '' : trailed ? 'trail' : l.stopLoss === x.brokeEvenAt ? 'break_even' : 'fixed',
  }
  return { exits }
}
const levelOf = (t: NonNullable<MockExits['trail']>, dir: number) => (t.pct ? t.best! * (1 - (dir * t.pct) / 100) : t.best! - dir * t.distance)

/** One look: the trail arms and ratchets, the stop only ever tightens. */
function advance(l: Lot, mark: number) {
  const t = l.exits?.trail, dir = Math.sign(l.qty)
  if (!t) return
  if (t.best == null && dir * (mark - l.avgPrice * (1 + (dir * (t.armPct ?? 0)) / 100)) >= 0) t.best = mark
  if (t.best == null) return
  if (dir * (mark - t.best) > 0) t.best = mark
  if (l.stopLoss == null || dir * (levelOf(t, dir) - l.stopLoss) > 0) l.stopLoss = levelOf(t, dir)
}

/** Why a PATCH can't put the stop there (null takes it off): an armed trail would put it back. */
export function trailRefusal(l: Lot, stop: number | null): string | null {
  const t = l.exits?.trail, dir = Math.sign(l.qty)
  if (t?.best == null || (stop != null && dir * (levelOf(t, dir) - stop) <= 0)) return null
  return `A trailing stop holds this position's stop at ${money(levelOf(t, dir))}. Change or remove the trailing stop to loosen it.`
}

/** The plan as a lot's exits, refused by the API's rules and in its words. */
export function resolveExits(plan: ExitPlan | undefined, l: Lot, price: number, fee: number, refuse: (msg: string) => never): MockExits | undefined {
  if (!plan || (!plan.targets?.length && !plan.trail && !plan.breakEven)) return undefined
  const dir = Math.sign(l.qty)
  const risk = l.stopLoss != null && dir * (l.avgPrice - l.stopLoss) > 0 ? l.avgPrice - l.stopLoss : 0
  const targets = (plan.targets ?? []).map((t) => {
    if ((t.price == null) === (t.r == null)) refuse('Give each target either a price or a multiple of the risk (r).')
    if (t.r != null && !risk) refuse(`A target in R needs a stop on the losing side of your entry (${money(l.avgPrice)}): R is the distance between them.`)
    const at = t.price ?? l.avgPrice + t.r! * risk
    if (!(dir * (at - price) > 0)) refuse(`For a ${dir > 0 ? 'long' : 'short'}, every target must be ${dir > 0 ? 'above' : 'below'} the price (${money(price)}).`)
    if (!(t.sharePct > 0 && t.sharePct <= 100)) refuse("Each target's share must be more than 0% and at most 100%.")
    return { price: at, share: t.sharePct, fill: null }
  })
  const total = targets.reduce((a, t) => a + t.share, 0)
  if (targets.length > 4) refuse('A position takes at most 4 targets.')
  if (total > 100.1) refuse(`The targets add up to ${total}% of the position; they can't pass 100%.`)
  if (plan.breakEven && !targets.length) refuse('Moving the stop to break-even needs a first target.')
  targets.sort((a, b) => dir * (a.price - b.price))
  const even = breakEvenAt(l.avgPrice, dir, fee)
  if (plan.breakEven && dir * (targets[0].price - even) <= 0) refuse(`Target 1 (${money(targets[0].price)}) is not past your break-even (${money(even)} with fees), so the stop can't move there after it.`)
  const t = plan.trail
  const was = l.exits?.trail
  const same = t && was && (['pct', 'atr', 'interval', 'armPct'] as const).every((k) => (t[k] ?? 0) === (was[k] ?? 0))
  // The mock's daily ATR is 2% of the price; the API measures it from candles.
  const trail = !t ? null : same ? was : { ...t, distance: t.atr ? t.atr * price * 0.02 : 0, best: null }
  return { targets, breakEven: !!plan.breakEven, brokeEvenAt: null, trail }
}

type Ctx<S> = { s: S; body: any; id: string }
type Deps<S> = {
  on: (method: string, path: string, handler: (c: Ctx<S>) => unknown, status?: number) => unknown
  fail: (status: number, code: string, message: string) => never
  mark: (symbol: string) => number
  /** Runs `fn` with the symbol at another price. */
  at: <T>(symbol: string, price: number, fn: () => T) => T
  lots: (s: S) => Map<string, Lot>
  feeRate: (s: S) => number
  placeOrder: (s: S, o: OrderRequest) => Trade
  portfolioOf: (s: S) => Portfolio
  clone: (s: S) => S
  filled: (s: S, proposalId: string) => boolean
  book: (s: S, proposalId: string, trade: Trade) => void
  alerts: (s: S) => Alert[]
  alertRoute: { handler: (c: any) => unknown } // POST /api/alerts, which learns to take exits and an expiry
  revise: (s: S) => void
}

export function mountExits<S>(d: Deps<S>) {
  const bad = (msg: string): never => d.fail(400, 'bad_request', msg)
  const plainAlert = d.alertRoute.handler
  const createAlert = (s: S, r: AlertRequest) => (plainAlert({ s, body: r }) as { alert: Alert }).alert
  const lotOf = (s: S, symbol: string) => d.lots(s).get(symbol) ?? d.fail(404, 'not_found', `No open ${symbol} position.`)

  d.on('POST', '/api/portfolio/close', ({ s, body }) => {
    const { symbol, pct, qty, proposalId } = body as { symbol: string; pct?: number; qty?: number; proposalId?: string }
    const lot = d.lots(s).get(symbol) ?? d.fail(404, 'not_found', 'position not found')
    if (pct != null && qty != null) bad('Give pct or qty, not both.')
    if (pct != null && !(pct > 0 && pct <= 100)) bad('pct must be more than 0 and at most 100.')
    if (qty != null && !(qty > 0)) bad('qty must be positive')
    if (proposalId && d.filled(s, proposalId)) d.fail(409, 'conflict', 'This proposal was already filled.')
    const held = Math.abs(lot.qty), part = Math.min(held, qty ?? (held * (pct ?? 100)) / 100)
    if (part < held && part * d.mark(symbol) < 1) bad('That part is worth less than $1. Close more, or all of it.')
    const note = part === held ? '' : pct != null ? `Closed ${pct}%` : 'Partial close'
    const trade = d.placeOrder(s, { symbol, side: lot.qty > 0 ? 'sell' : 'buy', qty: part, source: 'manual', note })
    if (proposalId) d.book(s, proposalId, trade)
    // The steps still waiting were building this position. One whose first step is a resting order has nothing filled here.
    const stepOnes = new Set(d.alerts(s).filter((a) => a.group?.step === 1).map((a) => a.group!.id))
    if (!d.lots(s).has(symbol))
      for (const a of d.alerts(s))
        if (a.symbol === symbol && a.status === 'active' && a.group?.kind === 'staged' && !stepOnes.has(a.group.id))
          Object.assign(a, { status: 'cancelled', error: 'The position these steps were building was closed.' })
    return { trade, portfolio: d.portfolioOf(s) }
  })

  d.on('PUT', '/api/portfolio/positions/:id/exits', ({ s, id, body }) => {
    const lot = lotOf(s, id.toUpperCase()), px = d.mark(id.toUpperCase()), dir = Math.sign(lot.qty)
    const { stopLoss, takeProfit, expectQty, ...plan } = body as ExitPlan & { stopLoss?: number | null; takeProfit?: number | null; expectQty?: number }
    if (expectQty != null && Math.abs(lot.qty - expectQty) > 1e-6 * Math.abs(lot.qty)) d.fail(409, 'conflict', 'The position changed in the meantime. Look at it again, then set its exits.')
    if (stopLoss != null && !(dir * (px - stopLoss) > 0)) bad(`For a ${dir > 0 ? 'long' : 'short'}, the stop must be ${dir > 0 ? 'below' : 'above'} the price (${money(px)}).`)
    const next: Lot = { ...lot, ...(stopLoss !== undefined && { stopLoss }), ...(takeProfit !== undefined && { takeProfit }) }
    next.exits = resolveExits(plan, next, px, d.feeRate(s), bad)
    advance(next, px)
    Object.assign(lot, next)
    d.revise(s)
    return { portfolio: d.portfolioOf(s) }
  })

  /** What the 15 s look would do at `price`: the targets it has passed, nearest first, then the break-even move and the trail. */
  d.on('POST', '/__e2e/look', ({ s, body }) => {
    const { symbol, price } = body as { symbol: string; price: number }
    d.at(symbol, price, () => {
      for (const [i, t] of (lotOf(s, symbol).exits?.targets ?? []).entries()) {
        const lot = d.lots(s).get(symbol)
        if (!lot?.exits || t.fill || Math.sign(lot.qty) * (price - t.price) < 0) continue
        const x = lot.exits, dir = Math.sign(lot.qty), qty = (Math.abs(lot.qty) * t.share) / leftOf(x)
        const trade = d.placeOrder(s, { symbol, side: dir > 0 ? 'sell' : 'buy', qty, source: 'take_profit' as OrderRequest['source'], note: `Target ${i + 1} of ${x.targets.length}` })
        t.fill = { qty, pnl: trade.realizedPnl, at: trade.createdAt, price: trade.price }
        const left = d.lots(s).get(symbol)
        if (left && x.breakEven && x.brokeEvenAt == null) left.stopLoss = x.brokeEvenAt = breakEvenAt(left.avgPrice, dir, d.feeRate(s))
      }
      const lot = d.lots(s).get(symbol)
      if (lot) advance(lot, price)
    })
    return { portfolio: d.portfolioOf(s) }
  })

  const EXPIRY = 366 * 86_400_000
  /** Checks what an order carries for later and puts it on the alert it became. */
  function carry(s: S, a: Alert, r: AlertRequest) {
    const undo = (msg: string): never => (d.alerts(s).splice(d.alerts(s).indexOf(a), 1), bad(msg))
    if ((r.exits || r.expiresAt) && (a.trigger !== 'price' || a.action === 'notify')) undo('Exits and an expiry need a buy or sell at a price.')
    if (r.expiresAt) {
      const ms = Date.parse(r.expiresAt) - Date.now()
      if (!(ms >= 55_000 && ms <= EXPIRY)) undo('expiresAt must be between a minute and a year from now.')
      a.expiresAt = r.expiresAt
    }
    const x = r.exits && resolveExits(r.exits, { qty: a.action === 'buy' ? 1 : -1, avgPrice: a.price!, stopLoss: a.stopLoss, takeProfit: null }, a.price!, d.feeRate(s), undo)
    if (x) a.exits = planOf(x)
    if (r.sure) a.sure = r.sure
    return a
  }
  const planOf = (x: MockExits): ExitPlan => ({
    ...(x.targets.length && { targets: x.targets.map((t) => ({ price: t.price, sharePct: t.share })) }),
    ...(x.breakEven && { breakEven: true }),
    ...(x.trail && { trail: { pct: x.trail.pct, atr: x.trail.atr, interval: x.trail.interval, armPct: x.trail.armPct, distance: x.trail.distance } }),
  })

  d.alertRoute.handler = ({ s, body }: Ctx<S>) => ({ alert: carry(s, createAlert(s, body), body) })

  d.on('POST', '/api/alerts/oco', ({ s, body }) => {
    const orders = (body as { orders: AlertRequest[] }).orders
    if (orders?.length !== 2) bad('Send exactly two orders.')
    const id = randomUUID()
    const alerts: Alert[] = []
    for (const [i, r] of orders.entries())
      try {
        alerts.push(Object.assign(carry(s, createAlert(s, r), r), { group: { id, kind: 'oco' as const, step: i + 1, size: 2 } }))
      } catch (err) {
        for (const a of alerts) d.alerts(s).splice(d.alerts(s).indexOf(a), 1) // both or neither
        throw err
      }
    return { alerts }
  }, 201)

  function preview(s: S, p: StagedPlan): StagedPreview {
    const mark = d.mark(p.symbol), dir = p.side === 'sell' ? -1 : 1, better = dir > 0 ? 'below' : 'above'
    if (!(p.steps >= 2 && p.steps <= 10)) bad('Use 2 to 10 steps.')
    if (!(p.to > 0) || (!p.now && !(p.from! > 0))) bad('Give the first and the last price.')
    if (!(p.notional > 0)) bad('Give the total size in USD.')
    const first = p.now ? mark : p.from!
    if (!p.now && dir * (mark - first) <= 0) bad(`The first step must be ${better} the price (${money(mark)}). To start now, place the first step at market.`)
    if (dir * (first - p.to) <= 0) bad(`The last step must be ${better} the first (${money(first)}).`)
    const parts = Array.from({ length: p.steps }, (_, i) => (p.weighting === 'rising' ? i + 1 : 1)), all = parts.reduce((a, b) => a + b, 0)
    if ((p.notional * parts[0]) / all < 10) bad('Each step must be at least $10. Use fewer steps or a larger size.')
    if (p.stopLoss != null && !(dir * (p.to - p.stopLoss) > 0)) bad(`The stop must be ${better} the last step (${money(p.to)}), or it would close the position before the steps are done.`)
    if (Math.sign(d.lots(s).get(p.symbol)?.qty ?? 0) * dir < 0) bad(`You hold ${p.symbol} the other way. These steps would close it instead of building a position; close it first.`)

    const book = d.clone(s), warnings: string[] = [], equity = d.portfolioOf(s).equity
    let liq: number | null = null, gone = false, refused = 0, fees = 0
    const steps = parts.map((part, i): StagedPreview['steps'][number] => {
      const price = Number((first + ((p.to - first) * i) / (p.steps - 1)).toPrecision(6)), notional = Math.round((p.notional * part * 100) / all) / 100
      const step = { n: i + 1, price, notional, now: !!p.now && i === 0, status: 'ok' as 'ok' | 'no_margin' | 'liquidated', qty: 0, avgPrice: 0, value: 0, margin: null as number | null, marginRatioPct: null as number | null, liquidationPrice: null as number | null }
      return d.at(p.symbol, price, () => {
        if (!gone && (d.portfolioOf(book).perp?.marginRatioPct ?? 0) >= 100) {
          gone = true
          warnings.push(`Your account would be liquidated at about ${money(liq ?? price)}, before step ${i + 1} at ${money(price)}. Use less leverage, a smaller size or a stop.`)
        }
        if (gone) return { ...step, status: 'liquidated' }
        try {
          fees += d.placeOrder(book, { symbol: p.symbol, side: p.side, notional, leverage: p.leverage }).fee
        } catch (err) {
          if ((err as { code?: string }).code !== 'insufficient_buying_power') throw err
          step.status = 'no_margin'
          refused++
        }
        const b = d.portfolioOf(book), pos = b.positions.find((x) => x.symbol === p.symbol)
        if (!pos) return step
        liq = pos.perp?.liquidationPrice ?? null
        return { ...step, qty: pos.qty, avgPrice: pos.avgPrice, value: Math.abs(pos.marketValue), margin: pos.perp?.marginUsed ?? null, marginRatioPct: b.perp?.marginRatioPct ?? null, liquidationPrice: liq }
      })
    })
    if (refused) warnings.push(`${refused} of ${p.steps} steps would be refused: the account can't carry them${d.portfolioOf(s).perp ? ' on its margin' : ' within 2× its equity'}.`)
    const end = d.lots(book).get(p.symbol), fee = d.feeRate(s)
    let stopPnl: number | null = null
    if (p.stopLoss != null && end && !gone) {
      const px = p.stopLoss * (1 - dir * SLIPPAGE)
      stopPnl = end.qty * (px - end.avgPrice) - Math.abs(end.qty) * px * fee - fees
      if (liq != null && dir * (liq - p.stopLoss) >= 0) warnings.push(`The stop at ${money(p.stopLoss)} is past the liquidation price of the full position (about ${money(liq)}), so the account is liquidated first.`)
    }
    const x = end && resolveExits(p.exits, { qty: dir, avgPrice: end.avgPrice, stopLoss: p.stopLoss ?? null, takeProfit: null }, first, fee, bad)
    return { symbol: p.symbol, side: p.side, mark, steps, stopPnl, stopPnlPct: stopPnl == null ? null : (stopPnl / equity) * 100, warnings, exits: x ? planOf(x) : null }
  }

  d.on('POST', '/api/alerts/staged/preview', ({ s, body }) => ({ preview: preview(s, body) }))
  d.on('POST', '/api/alerts/staged', ({ s, body }) => {
    const p = body as StagedPlan & Pick<AlertRequest, 'expiresAt' | 'note' | 'source' | 'proposalId' | 'sure'>
    if (p.proposalId && (d.filled(s, p.proposalId) || d.alerts(s).some((a) => a.proposalId === p.proposalId))) d.fail(409, 'conflict', 'This entry was already placed.')
    const v = preview(s, p), id = randomUUID()
    let trade: Trade | null = null
    if (p.now) {
      trade = d.placeOrder(s, { symbol: p.symbol, side: p.side, notional: v.steps[0].notional, leverage: p.leverage, stopLoss: p.stopLoss, takeProfit: p.takeProfit, exits: v.exits ?? undefined, note: `Step 1 of ${p.steps}` })
      if (p.proposalId) d.book(s, p.proposalId, trade)
    }
    const alerts = v.steps.filter((x) => !x.now).map((x, i) => {
      const r: AlertRequest = { symbol: p.symbol, op: p.side === 'buy' ? 'below' : 'above', price: x.price, action: p.side, notional: x.notional, stopLoss: p.stopLoss, takeProfit: p.takeProfit, leverage: p.leverage, note: p.note, source: p.source, ...(i === 0 && { proposalId: p.proposalId }) }
      const a = createAlert(s, r)
      return Object.assign(a, { group: { id, kind: 'staged' as const, step: x.n, size: p.steps } }, p.expiresAt && { expiresAt: p.expiresAt }, v.exits && { exits: v.exits }, p.sure && { sure: p.sure })
    })
    return { trade, alerts, preview: v }
  }, 201)

  d.on('DELETE', '/api/alerts/groups/:id', ({ s, id }) => {
    const group = d.alerts(s).filter((a) => a.group?.id === id), open = group.filter((a) => a.status === 'active')
    if (!group.length) d.fail(404, 'not_found', 'not found')
    if (!open.length) d.fail(409, 'conflict', 'None of these orders is still working.')
    for (const a of open) a.status = 'cancelled'
  }, 204)
}
