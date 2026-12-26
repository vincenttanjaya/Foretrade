import { useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { AssetIcon } from '../../components/ui/AssetIcon'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { Card } from '../../components/ui/Card'
import { PriceChange } from '../../components/ui/PriceChange'
import { cx } from '../../lib/cx'
import { fmtDate, fmtPct, fmtPrice, fmtQty, fmtUsd } from '../../lib/format'
import type { LiveAccount, LivePosition } from '../../lib/live'
import { SaveReason } from '../ideas/reasons/SaveReason'
import { danger, exitText, liquidationText } from './words'

/** Beside every number from a real account, so it is never taken for a paper one. */
export function RealBadge() {
  return (
    <span className="inline-flex h-5 shrink-0 items-center rounded-md bg-ink px-1.5 font-mono text-[10.5px] font-semibold tracking-[0.08em] whitespace-nowrap text-ink-fg uppercase">Real</span>
  )
}

const FLAGS = { past: 'Past liquidation', close: 'Very close', near: 'Close', far: '', unknown: '' }

export function PositionCard({ p, account, showAccount, stale, watch, onEdit, onClose, onDelete }: {
  p: LivePosition
  account: LiveAccount
  showAccount: boolean
  stale: boolean
  watch?: ReactNode // how the position watch sees it
  onEdit: () => void
  onClose: () => void
  onDelete: () => void
}) {
  const [open, setOpen] = useState(false)
  const kind = danger(p)
  const flag = FLAGS[kind]
  const leverage = p.leverage == null ? '' : ` ${fmtQty(p.leverage)}×`
  const name = `${p.symbol} ${p.side}${leverage}`
  return (
    <Card role="article" aria-label={`Real position: ${name}`} className="flex flex-col p-4 sm:p-5">
      <div className="flex items-start justify-between gap-3">
        <div className="flex min-w-0 items-center gap-3">
          <AssetIcon symbol={p.symbol} size={36} />
          <div className="min-w-0">
            {p.known ? (
              <Link to={`/trade/${encodeURIComponent(p.symbol)}`} className="-my-2 inline-flex min-h-11 items-center text-[17px] font-semibold text-text underline-offset-4 hover:underline">
                {p.symbol}
              </Link>
            ) : (
              <span className="block truncate text-[17px] font-semibold">{p.symbol}</span>
            )}
            <div className="mt-0.5 flex flex-wrap items-center gap-1.5">
              <RealBadge />
              <Badge tone={p.side === 'long' ? 'up' : 'down'}>
                {p.side}
                {leverage}
              </Badge>
              {showAccount && <span className="truncate text-xs text-muted">{account.label}</span>}
            </div>
          </div>
        </div>
        <div className={cx('shrink-0 text-right', stale && 'opacity-60')}>
          {p.unrealizedPnl == null ? (
            <span className="text-sm text-muted">No price</span>
          ) : (
            <>
              <PriceChange kind="usd" value={p.unrealizedPnl} className="text-[17px] font-semibold" />
              <div className="mt-1 text-xs text-muted tabular-nums">
                {p.unrealizedPctMargin != null && <>{fmtPct(p.unrealizedPctMargin, { sign: true, decimals: 1 })} of margin</>}
              </div>
            </>
          )}
        </div>
      </div>

      <dl className="mt-4 space-y-2.5 text-sm">
        <Line label={p.liquidationEstimated || p.liquidationMovePct == null ? 'Liquidation, estimated' : 'Liquidation'}>
          <span className={cx('font-medium', (kind === 'past' || kind === 'close') && 'text-down')}>{liquidationText(p)}</span>
          {flag && (
            <Badge tone={kind === 'near' ? 'accent' : 'down'} className="ml-2 align-middle">
              {flag}
            </Badge>
          )}
          {p.stopped && <span className="block text-[13px] text-muted">The price has stopped moving, so this may be wrong.</span>}
        </Line>
        <Line label="Stop">
          {p.stop ? (
            <>
              {exitText(p, 'stop')}
              {p.stop.pastLiquidation && <span className="mt-0.5 block text-down">Liquidation comes before this stop, so it would not protect you.</span>}
            </>
          ) : p.stops === 'unknown' ? (
            <span className="text-muted">{account.venue === 'import' ? 'Unknown: a file of trades does not tell.' : 'Unknown: there is an order here that Foretrade could not read. Check your stop on the exchange.'}</span>
          ) : (
            <>
              <span className="font-medium">No stop set.</span> <span className="text-muted">Only you, or the liquidation, would close this.</span>
            </>
          )}
        </Line>
        {p.target && <Line label="Target">{exitText(p, 'target')}</Line>}
        {p.partial && (
          <Line label="Check">
            <span className="text-muted">The file starts after this position was opened, so its size and entry may be wrong.</span>
          </Line>
        )}
      </dl>

      {watch}

      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="mt-2 -mb-2 inline-flex min-h-11 items-center self-start text-[13px] font-medium text-accent-ink underline-offset-4 hover:underline"
      >
        {open ? 'Hide details' : 'Details'}
        <span className="sr-only"> of {name}</span>
      </button>
      {open && (
        <dl className="mt-2 grid grid-cols-2 gap-x-4 gap-y-3 border-t border-border pt-4 text-sm">
          <Fact label="Size" value={fmtQty(p.qty)} sub={fmtUsd(p.notional)} />
          <Fact label="Margin" value={fmtUsd(p.margin)} sub={p.marginMode && (p.marginMode === 'cross' ? 'shared (cross)' : 'its own (isolated)')} />
          <Fact label="Entry" value={fmtPrice(p.entry)} />
          <Fact label="Price now" value={fmtPrice(p.mark)} sub={p.markSource && `from ${p.markSource}`} />
          <Fact label="Profit, % of equity" value={fmtPct(p.unrealizedPctEquity, { sign: true })} />
          <Fact
            label={account.estimated ? 'Funding a day, about' : 'Funding a day, now'}
            value={fmtUsd(p.fundingPerDay, { sign: true })}
            sub={p.fundingRatePct != null && `${fmtPct(p.fundingRatePct, { sign: true, decimals: 4 })} an hour`}
          />
          <Fact label="Funding so far" value={fmtUsd(p.fundingPaid, { sign: true })} sub={p.fundingPaid != null && (p.fundingPaid < 0 ? 'paid' : 'received')} />
          <Fact label="Fees so far" value={fmtUsd(p.fees)} />
          <Fact label="Opened" value={fmtDate(p.openedAt, { time: true })} wide />
        </dl>
      )}
      {p.known && <SaveReason symbol={p.symbol} side={p.side} origin="real" size="sm" className="mt-3 min-h-11 self-start" />}
      {p.id && (
        <div className="mt-4 flex flex-wrap gap-2 border-t border-border pt-4">
          <Button variant="secondary" className="min-h-11" onClick={onClose} aria-label={`Close ${name}`}>
            I closed it
          </Button>
          <Button variant="secondary" className="min-h-11" onClick={onEdit} aria-label={`Edit ${name}`}>
            Edit
          </Button>
          <Button variant="ghost" className="min-h-11" onClick={onDelete} aria-label={`Delete ${name}`}>
            Delete
          </Button>
        </div>
      )}
    </Card>
  )
}

function Line({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="sm:grid sm:grid-cols-[9rem_minmax(0,1fr)] sm:gap-3">
      <dt className="text-[13px] text-muted">{label}</dt>
      <dd className="leading-relaxed tabular-nums">{children}</dd>
    </div>
  )
}

function Fact({ label, value, sub, wide }: { label: string; value: string; sub?: ReactNode; wide?: boolean }) {
  return (
    <div className={cx('min-w-0', wide && 'col-span-2')}>
      <dt className="text-[13px] text-muted">{label}</dt>
      <dd className="mt-0.5 font-medium tabular-nums">
        {value}
        {sub && <span className="block text-xs font-normal text-muted">{sub}</span>}
      </dd>
    </div>
  )
}
