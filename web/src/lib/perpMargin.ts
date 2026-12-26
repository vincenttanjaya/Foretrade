// Tiered margins of a perp position (contract "Perp accounts"): each tier's rate holds for the part of the value inside it.
// Mirrors api/internal/paper/perp.go. No imports beyond types: the mock API runs it under Node.
import type { PerpTerms } from './types'

type Tiers = Pick<PerpTerms, 'tiers' | 'wholeTier' | 'noClosingFee'>
type Tier = PerpTerms['tiers'][number]

/** Adds up `rate` over the value; the last tier goes on past its end. */
function tiered({ tiers }: Tiers, value: number, rate: (t: Tier) => number) {
  let total = 0
  let from = 0
  for (const [i, t] of tiers.entries()) {
    if (i === tiers.length - 1 || value <= t.upTo) return total + (value - from) * rate(t)
    total += (t.upTo - from) * rate(t)
    from = t.upTo
  }
  return total
}

export const initialMargin = (terms: Tiers, value: number, leverage: number) =>
  terms.wholeTier
    ? value / Math.min(leverage, (terms.tiers.find((t) => value <= t.upTo) ?? terms.tiers[terms.tiers.length - 1]).maxLeverage)
    : tiered(terms, value, (t) => 1 / Math.min(leverage, t.maxLeverage))

/** What a venue adds to a tier's rate: the taker fee of closing, or nothing. */
const closing = (terms: Tiers, feeRate: number) => (terms.noClosingFee ? 0 : feeRate)

export const maintenanceMargin = (terms: Tiers, value: number, feeRate: number) => tiered(terms, value, (t) => t.maintenanceRate + closing(terms, feeRate))

/**
 * The mark of a signed `qty` at which the account's equity meets its maintenance margin, `others` of which belongs to its
 * other positions. Null when no price of this one alone gets there.
 */
export function liquidationPrice(terms: Tiers, feeRate: number, qty: number, mark: number, equity: number, others: number) {
  if (!qty) return null
  const size = Math.abs(qty)
  let below = 0
  let from = 0
  for (const [i, t] of terms.tiers.entries()) {
    const rate = t.maintenanceRate + closing(terms, feeRate)
    const p = (qty * mark - (equity - others) + below - from * rate) / (qty - size * rate)
    if (i === terms.tiers.length - 1 || size * p <= t.upTo) return p > 0 && Number.isFinite(p) ? p : null
    below += (t.upTo - from) * rate
    from = t.upTo
  }
  return null
}
