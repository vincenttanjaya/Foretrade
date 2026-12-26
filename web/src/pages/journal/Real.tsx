// What only the real accounts need said: how far their history goes, and what is missing from the figures.
import { Link } from 'react-router'
import { buttonClass } from '../../components/ui/Button'
import { EmptyState } from '../../components/ui/EmptyState'
import { fmtDate } from '../../lib/format'
import type { RealAccount, Stats } from '../../lib/journal'
import { sourceOf } from '../../lib/live'

const name = (a: RealAccount) => `${a.name} (${sourceOf(a.venue)})`

/** How far an account's history goes, as the rest of a sentence. */
function reach(a: RealAccount) {
  if (a.problem === 'no_account') return 'the exchange no longer finds it, so newer trades are missing.'
  if (a.problem.startsWith('key_')) return 'Foretrade can’t use its key now, so newer trades are missing. Open My trades to see why.'
  if (a.problem) return 'it can’t be read just now, so the newest trades may be missing.'
  if (a.limited) return 'it has more trades than Foretrade keeps, so the newest are missing.'
  if (a.reading) return 'its past is still being read, so the newest trades may be missing.'
  return a.since ? `trades from ${fmtDate(a.since)} on.` : 'no trades yet.'
}

/** Which accounts the figures below come from. */
export function AccountNotes({ accounts }: { accounts: RealAccount[] }) {
  return (
    <div className="mb-5 text-[13px] leading-relaxed text-muted">
      <ul aria-label="Real accounts read">
        {accounts.map((a, i) => (
          <li key={i}><span className="font-medium text-text">{name(a)}</span>: {reach(a)}</li>
        ))}
      </ul>
      <p>Foretrade only reads these. It can’t place or change an order there.</p>
    </div>
  )
}

export function NoReal({ accounts }: { accounts: RealAccount[] }) {
  return accounts.length > 0 ? (
    <EmptyState title="No real trades yet" description="Your accounts are connected. What you trade there shows up here once it has been read." action={<Link to="/live" className={buttonClass('secondary', 'md', 'min-h-11')}>Open My trades</Link>} />
  ) : (
    <EmptyState
      title="No real account yet"
      description="Add one on My trades: your public PopDEX address, a key from Binance or Bitget that can only read, a file from your exchange, or a position you type in. Foretrade only reads it, and refuses a key that could trade."
      action={<Link to="/live" className={buttonClass('primary', 'md', 'min-h-11')}>Add a real account</Link>}
    />
  )
}

/** What the figures leave out, a sentence each. */
export function realCaveats(s: Stats): string[] {
  const n = (count: number, one: string, many: string) => (count ? `${count} ${count === 1 ? one : many}` : '')
  return [
    n(s.partial, 'trade is over, but some of its fills are missing, so its result isn’t known and it isn’t counted.', 'trades are over, but some of their fills are missing, so their results aren’t known and they aren’t counted.'),
    n(s.unverified, 'trade comes without your exchange’s own result to compare with, so Foretrade can’t tell if an older part is missing.', 'trades come without your exchange’s own result to compare with, so Foretrade can’t tell if an older part of them is missing.'),
    n(s.feesMissing, 'trade paid fees in another coin. Those fees aren’t in its result.', 'trades paid fees in another coin. Those fees aren’t in their results.'),
    n(s.fundingMissing, 'trade has funding costs that aren’t known, so its real result may be a little lower or higher.', 'trades have funding costs that aren’t known, so their real results may be a little lower or higher.'),
  ].filter(Boolean)
}
