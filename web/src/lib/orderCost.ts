// What a market order would cost on the exchange's own order book (contract "Order cost"): GET /api/market/order-cost.
import { get, qs } from './api'
import type { Side } from './types'

export type OrderCost = {
  symbol: string
  side: Side
  notional: number
  leverage: number
  venue: string // "PopDEX"; '' when neither exchange lists it
  contract: string
  reason: string // why a part is null; '' when everything is known
  book: { bid: number; ask: number; mid: number; spreadUsd: number; spreadPct: number; asOf: string; ageSeconds: number } | null
  fits: boolean | null
  fitsUsd: number
  truncated: boolean // the exchange has more prices than were read
  entry: { avg: number; slippagePct: number; slippageUsd: number; levels: number } | null
  feeRatePct: number | null
  feeEstimated: boolean
  feeUsd: number | null
  roundTrip: { usd: number; pct: number; feesUsd: number; margin: number | null; ofMarginPct: number | null; breakEvenPct: number } | null
  smallestUsd: number | null // the exchange's smallest order, when this one is below it
}

export const orderCost = (q: { symbol: string; side: Side; notional: number; leverage: number }, signal?: AbortSignal) => get<OrderCost>(`/api/market/order-cost${qs(q)}`, signal)

/** A small percentage with the digits that matter: "0.004%", "0.15%", "12.3%"; one below them reads "<0.001%". */
export function fmtSmallPct(n: number) {
  const a = Math.abs(n)
  if (a > 0 && a < 0.0005) return '<0.001%'
  return `${n.toFixed(a === 0 ? 2 : a < 0.1 ? 3 : a < 10 ? 2 : 1)}%`
}

/** How long ago the order book was the exchange's: "just now", "12 s ago", "3 min ago". */
export function fmtAge(seconds: number) {
  const s = Math.floor(seconds)
  if (s < 5) return 'just now'
  if (s < 90) return `${s} s ago`
  if (s < 90 * 60) return `${Math.round(s / 60)} min ago`
  return `${Math.round(s / 3600)} h ago`
}
