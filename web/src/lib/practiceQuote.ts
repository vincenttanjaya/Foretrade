// The sums a practice ticket shows before an order. The API fills every order; nothing here decides a result.
// Mirrors act in api/internal/practice/engine.go. No imports beyond types and margins: the mock API runs it under Node.
import type { PracticeTerms, Round, Side } from './practice'
import { initialMargin, liquidationPrice } from './perpMargin'

/** How the ticket sizes an order: by what is lost at the stop, or by the margin put up. */
export type Size = { by: 'risk' | 'margin'; pct: number }
export type Quote = {
  usd: number // the order's value
  margin: number // it takes
  stop: number | null
  target: number | null
  lossPct: number | null // of the account, at the stop; null without one, or when it comes too late
  liquidation: number | null
  late: boolean // the account is liquidated before the stop is reached
  problem: string // why it can't be placed; '' = it can
}

/** What a unit bought or sold at `px` loses by a close at `stop`, costs included (plan.LossAt and the order's own fee). */
function lossPerUnit(d: 1 | -1, px: number, stop: number, t: Pick<PracticeTerms, 'feeRate' | 'slippage'>) {
  const exit = stop * (1 - d * t.slippage)
  return d * (px - exit) + exit * t.feeRate + px * t.feeRate
}

/** The largest order that puts `margin` more behind a position worth `held`, its costs paid (strategy.OrderValue). */
function orderValue(t: PracticeTerms, leverage: number, equity: number, held: number, margin: number) {
  const before = initialMargin(t, held, leverage)
  const top = t.tiers[t.tiers.length - 1].upTo
  let lo = 0
  let hi = Math.min(margin * leverage, Math.max(top - held, 0))
  const fits = (v: number) => {
    const m = initialMargin(t, held + v, leverage)
    return m - before <= margin && m + v * (t.feeRate + t.slippage) <= equity
  }
  if (fits(hi)) return hi
  for (let i = 0; i < 60; i++) {
    const mid = (lo + hi) / 2
    if (fits(mid)) lo = mid
    else hi = mid
  }
  return lo
}

/** An order as the ticket has it, worked out at the last close the way the API will fill it. */
export function quote(r: Round, side: Side, o: { leverage: number; size: Size; stop: number | null; target: number | null }): Quote {
  const t = r.terms
  const d = side === 'long' ? 1 : -1
  const close = r.candles[r.candles.length - 1].c
  const px = close * (1 + d * t.slippage)
  const equity = r.account?.equity ?? r.startUsd
  const held = r.position?.value ?? 0
  const leverage = r.position?.leverage ?? o.leverage
  const { stop, target, size } = o
  const none: Quote = { usd: 0, margin: 0, stop, target, lossPct: null, liquidation: null, late: false, problem: '' }
  const say = (problem: string): Quote => ({ ...none, problem })
  if (r.position && r.position.side !== side) return say('Close the position first. Then you can trade the other way.')
  if (stop != null && !(d * (close - stop) > 0 && stop > 0)) return say(`The stop must be ${d > 0 ? 'below' : 'above'} the price.`)
  if (target != null && !(d * (target - close) > 0 && target > 0)) return say(`The target must be ${d > 0 ? 'above' : 'below'} the price.`)
  if (!(size.pct > 0 && size.pct <= 100)) return say('Give a size from 0 to 100%.')

  let usd: number
  if (size.by === 'risk') {
    if (stop == null) return say('A size from your risk needs a stop.')
    usd = ((equity * size.pct) / 100 / lossPerUnit(d, px, stop, t)) * px
    if (initialMargin(t, held + usd, leverage) + usd * (t.feeRate + t.slippage) > equity)
      return say(`That risk with a stop this close needs more than ${leverage}×. Use a wider stop, more leverage or less risk.`)
  } else usd = orderValue(t, leverage, equity, held, (equity * size.pct) / 100)
  if (usd < t.minOrderUsd) return say(held && size.by === 'margin' ? 'The account has no margin left to add with.' : `That is under the smallest order, $${t.minOrderUsd}.`)

  const qty = d * (usd / px + (r.position?.qty ?? 0))
  // The order's own cost is gone, and it is worth the close, not what was paid.
  const liquidation = liquidationPrice(t, t.feeRate, qty, close, equity - usd * (t.feeRate + t.slippage), 0)
  const late = stop != null && liquidation != null && d * (liquidation - stop) >= 0
  return {
    ...none,
    usd,
    margin: initialMargin(t, held + usd, leverage) - initialMargin(t, held, leverage),
    lossPct: stop == null || late ? null : (Math.max(lossPerUnit(d, px, stop, t) * (usd / px), 0) / equity) * 100,
    liquidation,
    late,
  }
}
