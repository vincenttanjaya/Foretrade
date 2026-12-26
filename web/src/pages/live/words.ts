// The page's wording for numbers that matter: how far the liquidation is, whether a stop is set, how old a reading is.
import { fmtPct, fmtPrice, fmtUsd } from '../../lib/format'
import type { LiveAccount, LivePosition } from '../../lib/live'

/** "40 s", "5 min", "3 h", "2 days" */
export function span(ms: number) {
  const s = Math.max(0, Math.round(ms / 1000))
  if (s < 60) return `${s} s`
  if (s < 3600) return `${Math.round(s / 60)} min`
  if (s < 48 * 3600) return `${Math.round(s / 3600)} h`
  return `${Math.round(s / 86400)} days`
}

const STALE_MS = 4 * 60_000 // a watched account is read every 30 s to 1 min

export type Freshness = { text: string; stale: boolean }

/** How old an account's numbers are; age is by the server's clock. */
export function freshness(a: LiveAccount, age: number): Freshness | null {
  if (a.venue !== 'popdex') return null // entered by hand or imported: priced now, never read
  if (!a.syncedAt)
    return a.problem
      ? { text: "PopDEX is not answering, so nothing has been read yet. Foretrade keeps trying.", stale: true }
      : { text: 'Reading the account…', stale: false }
  if (a.problem === 'no_account') return { text: `PopDEX no longer finds this account. These numbers are ${span(age)} old.`, stale: true }
  if (a.problem) return { text: `PopDEX is not answering. These numbers are ${span(age)} old.`, stale: true }
  return { text: `Updated ${span(age)} ago`, stale: age > STALE_MS }
}

export type Danger = 'past' | 'close' | 'near' | 'far' | 'unknown'

/** How close the liquidation is. */
export function danger(p: LivePosition): Danger {
  const move = p.liquidationMovePct
  if (move == null) return 'unknown'
  if (p.side === 'long' ? move >= 0 : move <= 0) return 'past'
  const size = Math.abs(move)
  return size < 5 ? 'close' : size < 12 ? 'near' : 'far'
}

export function liquidationText(p: LivePosition) {
  const kind = danger(p)
  if (kind === 'unknown') {
    if (p.liquidationUnknown === 'price') return 'Unknown: there is no price for this symbol here.'
    if (p.liquidationUnknown === 'others') return 'Unknown: another position on the same balance has no price here.'
    if (p.liquidationUnknown === 'leverage') return "Unknown: the file does not tell your leverage. State the account's balance to get an estimate."
    return 'By the estimate, no price would liquidate it.'
  }
  const price = fmtPrice(p.liquidationPrice)
  if (kind === 'past') return `The price is past the ${p.liquidationEstimated ? 'estimated ' : ''}liquidation at ${price}. Check your exchange.`
  return `${fmtPct(Math.abs(p.liquidationMovePct!), { decimals: 1 })} ${p.side === 'long' ? 'fall' : 'rise'} to ${price}`
}

/** "$97.00 · 3.0% away · −$30.00 from here", with what it leaves open. */
export function exitText(p: LivePosition, kind: 'stop' | 'target') {
  const x = p[kind]
  if (!x) return ''
  const parts = [fmtPrice(x.price)]
  if (x.movePct != null) parts.push(`${fmtPct(Math.abs(x.movePct), { decimals: 1 })} away`)
  parts.push(x.change != null ? `${fmtUsd(x.change, { sign: true })} from here` : `${fmtUsd(x.pnl, { sign: true })} in all`)
  if (x.coversPct < 99.95) parts.push(`closes ${fmtPct(x.coversPct, { decimals: 0 })} of it`)
  return parts.join(' · ')
}

/** All open positions, the closest to liquidation first. */
export function byDanger(accounts: LiveAccount[]) {
  const size = (p: LivePosition) => {
    if (p.liquidationMovePct == null) return Infinity
    return danger(p) === 'past' ? 0 : Math.abs(p.liquidationMovePct)
  }
  return accounts
    .flatMap((account) => account.positions.map((p) => ({ account, p })))
    .sort((a, b) => size(a.p) - size(b.p) || (b.p.notional ?? 0) - (a.p.notional ?? 0))
}

/** A number typed with or without thousands separators; null when it is none. */
export function typed(text: string) {
  const clean = text.trim().replace(/^\$/, '').replace(/,(?=\d{3}(\D|$))/g, '')
  if (!/^\d*\.?\d+$|^\d+\.$/.test(clean)) return null
  return Number(clean)
}

/** A date for <input type="datetime-local">, in the browser's time zone. */
export function localInput(iso: string | null) {
  const d = iso ? new Date(iso) : new Date()
  return new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}

/** "UTC+7", "UTC−3:30" for minutes ahead of UTC. */
export function zoneName(minutes: number) {
  if (!minutes) return 'UTC'
  const m = Math.abs(minutes)
  return `UTC${minutes < 0 ? '−' : '+'}${Math.floor(m / 60)}${m % 60 ? `:${String(m % 60).padStart(2, '0')}` : ''}`
}
