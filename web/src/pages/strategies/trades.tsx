import { Badge } from '../../components/ui/Badge'
import { Card, CardHeader } from '../../components/ui/Card'
import { PriceChange } from '../../components/ui/PriceChange'
import { cx } from '../../lib/cx'
import { fmtDate, fmtPrice } from '../../lib/format'
import type { BacktestTrade } from '../../lib/types'
import { isoAt } from './strategy'

const REASON: Record<BacktestTrade['reason'], string> = {
  signal: 'Signal',
  stop_loss: 'Stop loss',
  trailing_stop: 'Trailing stop',
  take_profit: 'Take profit',
  liquidation: 'Liquidated',
  end: 'End of test',
}

/** The trade log as a card: newest first. */
export function TradesCard({ trades, daily, modified }: { trades: BacktestTrade[]; daily: boolean; modified: boolean }) {
  return (
    <Card className="mt-6 overflow-hidden">
      <CardHeader
        label={modified ? 'Trade log · modified backtest' : 'Trade log'}
        title={trades.length ? `${trades.length === 100 ? 'Last 100' : trades.length} ${trades.length === 1 ? 'trade' : 'trades'}` : 'Trades'}
      />
      <TradesTable trades={trades} daily={daily} />
    </Card>
  )
}

/** `account`: also what each trade did to the whole account (a leveraged run). */
export function TradesTable({ trades, daily, account }: { trades: BacktestTrade[]; daily: boolean; account?: boolean }) {
  const rows = [...trades].reverse() // newest first
  const when = (t: number) => fmtDate(isoAt(t, daily), { time: !daily })
  const th = 'label px-3 py-2.5 font-medium whitespace-nowrap first:pl-5 last:pr-5'
  const td = 'px-3 py-3 whitespace-nowrap first:pl-5 last:pr-5'

  return rows.length ? (
    <div className="relative max-h-[480px] overflow-auto border-t border-border">
      <table className="w-full phone-cards text-[13px] md:min-w-[720px]">
        <thead className="sticky top-0 z-10 bg-surface-2 max-md:sr-only">
          <tr>
            <th className={cx(th, 'text-left')}>Side</th>
            <th className={cx(th, 'text-left')}>Entry</th>
            <th className={cx(th, 'text-left')}>Exit</th>
            <th className={cx(th, 'text-right')}>Entry price</th>
            <th className={cx(th, 'text-right')}>Exit price</th>
            <th className={cx(th, 'text-right')}>P&L</th>
            {account && <th className={cx(th, 'text-right')}>Account</th>}
            <th className={cx(th, 'text-left')}>Reason</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-border">
          {rows.map((t, i) => (
            <tr key={`${t.entryT}-${i}`}>
              <td className={cx(td, 'max-md:-order-2')}>
                <span className="inline-flex items-center gap-1.5 font-medium text-text">
                  <span aria-hidden="true" className={cx('text-[0.7em]', t.side === 'long' ? 'text-up' : 'text-down')}>
                    {t.side === 'long' ? '▲' : '▼'}
                  </span>
                  {t.side === 'long' ? 'Long' : 'Short'}
                </span>
              </td>
              <td data-label="Entry" className={cx(td, 'text-muted')}>{when(t.entryT)}</td>
              <td data-label="Exit" className={cx(td, 'text-muted')}>{when(t.exitT)}</td>
              <td data-label="Entry price" className={cx(td, 'text-right font-mono tabular-nums')}>{fmtPrice(t.entry)}</td>
              <td data-label="Exit price" className={cx(td, 'text-right font-mono tabular-nums')}>{fmtPrice(t.exit)}</td>
              <td data-label="P&L" className={cx(td, 'text-right max-md:order-first')}>
                <PriceChange value={t.pnlPct} />
              </td>
              {account && (
                <td data-label="Account" className={cx(td, 'text-right')}>
                  <PriceChange value={t.equityPct} />
                </td>
              )}
              <td className={td}>
                <Badge tone={t.reason === 'stop_loss' || t.reason === 'trailing_stop' || t.reason === 'liquidation' ? 'down' : t.reason === 'take_profit' ? 'up' : 'neutral'}>
                  {REASON[t.reason] ?? t.reason}
                </Badge>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  ) : (
    <p className="border-t border-border px-5 py-10 text-center text-sm text-muted">
      No trades: the entry rules never fired in this window. Loosen a threshold or try a longer interval.
    </p>
  )
}
