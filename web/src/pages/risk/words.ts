import { fmtDate, fmtPct, fmtUsd } from '../../lib/format'
import type { RiskBook, RiskPast, RiskPosition, RiskSummary } from '../../lib/risk'

export const usd = (x: number) => fmtUsd(x, { decimals: Math.abs(x) >= 100 || Number.isInteger(x) ? 0 : 2 })
/** Collateral that would have been enough: rounded up, so that the figure shown still is. */
export const enough = (x: number) => usd(Math.ceil(Math.max(x, 0.01)))
/** A share of the account or of the risk: one decimal under ten. */
export const share = (x: number) => fmtPct(x, { decimals: Math.abs(x) < 10 ? 1 : 0 })

/** When it was. A night is named by the day the market opened on, a week by both its ends. */
export function when(p: RiskPast) {
  if (p.kind === 'week') return `${fmtDate(p.from)} to ${fmtDate(p.to)}`
  if (p.kind === 'gap') return p.weekend ? `Weekend of ${fmtDate(p.from)}` : `Night before ${fmtDate(p.to)}`
  return fmtDate(p.from)
}

/** How it would have ended for the account. */
export function ending(p: RiskPast): string {
  const lost = p.lost.length ? `${p.lost.join(', ')} liquidated` : 'Liquidated'
  switch (p.fate) {
    case 'liquidated':
      return `${lost}${p.kind === 'week' && p.on ? ` on ${fmtDate(p.on)}` : ''}. ${enough(p.need)} more collateral would have kept it.`
    case 'maybe':
      return 'Close: a liquidation within the day was possible.'
    case 'kept':
      return p.kind === 'shock' ? 'Not liquidated.' : 'It would have lasted.'
    case 'unknown':
      return 'Whether it lasts is unknown: the money behind it, or a price, is missing.'
    default:
      return ''
  }
}

/** Past days that end in a liquidation, in words; unknown is never "none". */
export function liquidated(s: RiskSummary) {
  const n = s.past.liquidated
  if (!s.roomKnown) return n ? `At least ${n}` : 'Unknown'
  if (n) return `${n} of ${s.past.days.toLocaleString('en-US')}`
  return s.past.maybe ? `None for certain, ${s.past.maybe} possible` : 'None'
}

/** How far everything can move against the account at once. */
export function room(s: RiskSummary) {
  if (!s.roomKnown) return 'Unknown'
  if (s.roomPct == null) return 'No move does'
  return s.roomPct <= 0 ? 'None left' : fmtPct(s.roomPct, { decimals: 1 })
}

export const collateral = (s: RiskSummary) => (!s.roomKnown ? (s.past.need > 0 ? `At least ${enough(s.past.need)}` : 'Unknown') : s.past.need > 0 ? enough(s.past.need) : 'None needed')

export const bets = (s: RiskSummary) => (s.bets ? `${s.bets.effective.toFixed(1)} of ${s.bets.positions}` : 'Unknown')

export const LEFT_OUT: Record<Exclude<RiskPosition['leftOut'], ''>, (p: RiskPosition) => string> = {
  short: (p) => `${p.sessions} days of history, too few`,
  none: () => 'no price history here',
  unread: () => 'its history could not be read just now',
  unpriced: () => 'no price just now',
  small: () => 'smaller than the 40 largest',
}

/** Why no past day could be played on what an account holds. */
export function noAnswer(b: RiskBook) {
  if (b.positions.every((p) => p.leftOut === 'unpriced')) return 'There is no live price for what is open here, so no past day can be played on it.'
  if (b.positions.some((p) => p.leftOut === 'unread')) return 'No past day could be played on these positions just now: the daily prices could not be read. Try again in a few minutes.'
  return 'No past day can be played on these positions: none of them has a year of daily prices here.'
}
