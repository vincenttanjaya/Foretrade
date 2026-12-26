import { useState } from 'react'
import { Card } from '../../components/ui/Card'
import { errorMessage } from '../../lib/errors'
import { fmtDate, fmtPrice, fmtQty, fmtUsd } from '../../lib/format'
import { live, type LiveAccount, type LiveFill } from '../../lib/live'

const CAUSE = { liquidation: 'liquidated', adl: 'closed by the exchange (ADL)', stop: 'stop or target', delisting: 'delisted', '': '' }
const DOLLARS = ['', 'USD', 'USDT', 'USDC']

/** The newest executions of all accounts, read when opened. */
export function RecentFills({ accounts }: { accounts: LiveAccount[] }) {
  const [fills, setFills] = useState<LiveFill[] | null>(null)
  const [error, setError] = useState('')
  const total = accounts.reduce((n, a) => n + a.history.fills, 0)
  if (!total) return null

  async function load() {
    setError('')
    try {
      setFills((await live.fills()).fills)
    } catch (err) {
      setError(errorMessage(err))
    }
  }
  return (
    <details className="mt-6" onToggle={(e) => e.currentTarget.open && load()}>
      <summary className="flex min-h-11 cursor-pointer items-center text-sm font-medium">Latest trades ({total.toLocaleString('en-US')} stored)</summary>
      {error && <p role="alert" className="text-sm text-down">{error}</p>}
      {!fills && !error && <p role="status" className="text-sm text-muted">Loading…</p>}
      {fills && (
        <Card className="mt-2 divide-y divide-border">
          {fills.map((f) => (
            <div key={f.accountId + f.id} className="flex items-baseline justify-between gap-3 px-4 py-3 text-sm">
              <div className="min-w-0">
                <span className="font-medium">
                  {f.side === 'buy' ? 'Bought' : 'Sold'} {fmtQty(f.qty)} {f.symbol}
                </span>
                <span className="text-muted"> at {fmtPrice(f.price)}</span>
                <span className="block text-xs text-muted">
                  {fmtDate(f.at, { time: true })}
                  {CAUSE[f.cause] && ` · ${CAUSE[f.cause]}`}
                </span>
              </div>
              <div className="shrink-0 text-right text-xs tabular-nums">
                {!!f.realizedPnl && <span className={f.realizedPnl > 0 ? 'text-up' : 'text-down'}>{fmtUsd(f.realizedPnl, { sign: true })}</span>}
                <span className="block text-muted">{f.fee ? `fee ${DOLLARS.includes(f.feeAsset) ? fmtUsd(f.fee) : `${fmtQty(f.fee)} ${f.feeAsset}`}` : ''}</span>
              </div>
            </div>
          ))}
        </Card>
      )}
    </details>
  )
}
