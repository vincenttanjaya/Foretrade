// Margin math of an account on perp exchange rules (contract "Perp accounts"), for previews: the server decides.
// Mirrors api/internal/paper/perp.go; perp.test.ts and its Go tests share the same hand-worked numbers.
import { useState } from 'react'
import { api } from './api'
import { initialMargin, liquidationPrice, maintenanceMargin } from './perpMargin'
import type { Derivatives, PerpRules, Portfolio, Side } from './types'
import { usePoll } from './usePoll'

export type PerpOrder = { symbol: string; side: Side; notional: number; price: number; leverage: number }
export type PerpPreview = {
  qty: number // the signed position after the order
  margin: number // initial margin the order adds; ≤ 0 when it frees some
  fee: number
  feeRate: number // of the contract's venue
  ratioPct: number | null // the account's margin ratio after it; liquidated at 100, null with nothing open
  liquidationPrice: number | null // of this symbol, every other mark unchanged; null = no price of it alone
  fits: boolean // false: not enough margin
}

/** An order's effect on a cross-margined account, or null when it can't be worked out (standard account, no perp, no price). */
export function previewOrder(p: Portfolio, rules: PerpRules, o: PerpOrder): PerpPreview | null {
  const b = basis(p, rules, o)
  if (!b || !(o.notional > 0)) return null
  const signed = (b.dir * o.notional) / b.fill
  const qty = Math.abs(b.held + signed) * o.price < 0.01 ? 0 : b.held + signed
  const grows = Math.abs(qty) > Math.abs(b.held)
  const feeRate = b.terms.feeRate ?? rules.feeRate
  const fee = o.notional * feeRate
  const equity = b.equity + signed * (o.price - b.fill) - fee
  const value = Math.abs(qty) * o.price
  const own = initialMargin(b.terms, value, grows ? o.leverage : b.leverage) // an order that only reduces keeps the position's leverage
  const maintenance = b.otherMaintenance + maintenanceMargin(b.terms, value, rules.feeRate)
  return {
    qty,
    margin: own - b.ownUsed,
    fee,
    feeRate,
    ratioPct: maintenance > 0 ? (equity > 0 ? Math.min(1000, (maintenance / equity) * 100) : 1000) : null,
    liquidationPrice: liquidationPrice(b.terms, rules.feeRate, qty, o.price, equity, b.otherMaintenance),
    fits: !grows || (equity > 0 && equity >= b.otherUsed + own),
  }
}

/** The largest notional whose margin the account covers, on this side and at this leverage. */
export function maxOrder(p: Portfolio, rules: PerpRules, o: Omit<PerpOrder, 'notional'>) {
  const fits = (notional: number) => previewOrder(p, rules, { ...o, notional })?.fits ?? false
  if (!fits(1)) return 0
  let most = 1
  let over = 2
  while (over < 1e12 && fits(over)) [most, over] = [over, over * 2]
  while (over - most > 1e-3) {
    const mid = (most + over) / 2
    if (fits(mid)) most = mid
    else over = mid
  }
  return most
}

/** The account as the order meets it: this symbol at the order's price, the rest at their marks. */
function basis(p: Portfolio, rules: PerpRules, o: Omit<PerpOrder, 'notional'>) {
  const terms = rules.symbols[o.symbol]
  if (!p.perp || !terms || !(o.price > 0) || !(o.leverage >= 1)) return null
  const pos = p.positions.find((x) => x.symbol === o.symbol)
  const others = p.positions.filter((x) => x !== pos)
  const held = pos?.qty ?? 0
  const leverage = pos?.perp?.leverage || o.leverage
  const dir = o.side === 'buy' ? 1 : -1
  return {
    held,
    leverage,
    dir,
    fill: o.price * (1 + dir * rules.slippage),
    terms,
    equity: p.perp.marginEquity + held * (o.price - (pos?.markPrice ?? o.price)),
    ownUsed: initialMargin(terms, Math.abs(held) * o.price, leverage),
    otherUsed: others.reduce((a, x) => a + (x.perp?.marginUsed ?? 0), 0),
    otherMaintenance: others.reduce((a, x) => a + (x.perp?.maintenanceMargin ?? 0), 0),
  }
}

/** Funding of a position over a day at an hourly rate in percent, as a change in cash: a long pays a positive rate. */
export const fundingPerDay = (qty: number, price: number, hourlyPct: number) => -qty * price * (hourlyPct / 100) * 24 + 0

/** The venue terms, read once the account needs them and retried until they arrive. */
export function usePerpRules(on: boolean) {
  const [rules, setRules] = useState<PerpRules | null>(null)
  usePoll(() => api.perpRules().then(setRules, () => {}), 15_000, on && !rules)
  return rules
}

/** The taker fee an account pays, for copy: "0.1%" or "0.032%"; `venueFee` is the contract's own (PerpTerms.feeRate). */
export const feeText = (p: Portfolio | null | undefined, venueFee?: number) =>
  `${Number((((p?.perp ? (venueFee ?? p.perp.feeRate) : null) ?? 0.001) * 100).toFixed(4))}%`

/**
 * What a perp account pays funding on: PopDEX's own contract, or the venue behind the estimate where PopDEX lists none or
 * can't be read.
 */
export async function accountDerivatives(symbol: string): Promise<Derivatives | null> {
  const own = await api.derivatives(symbol, 'popdex').catch(() => null)
  return own?.derivatives ?? (await api.derivatives(symbol)).derivatives
}
