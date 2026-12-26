// The open positions on a phone: a card each, the result first, then how far the liquidation is, then the stop. Closing
// is the last thing on the card and asks once more, so a thumb that slips while scrolling closes nothing.
import { useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { AssetIcon } from '../../components/ui/AssetIcon'
import { Button } from '../../components/ui/Button'
import { PriceChange } from '../../components/ui/PriceChange'
import { Skeleton } from '../../components/ui/Spinner'
import { cx } from '../../lib/cx'
import { fmtPct, fmtPrice, fmtQty, fmtUsd } from '../../lib/format'
import type { Asset, Position } from '../../lib/types'
import { feedPriceLine } from '../strategies/quoteFeeds'
import { LevelEdit } from './LevelEdit'
import { PositionExits } from './PositionExits'

type Props = {
  positions: Position[] | null
  quotes?: Record<string, Asset | undefined>
  closing: string | null
  onClose: (symbol: string) => void
  active?: string
  onChanged?: () => void
  under?: (p: Position) => ReactNode // said right below a position's numbers
  paused?: boolean // a price the account's liquidation depends on is missing or old
}

export function PositionCards({ positions, quotes, closing, onClose, active, onChanged, under, paused }: Props) {
  if (!positions)
    return (
      <div role="status" aria-label="Loading positions" className="space-y-3 p-4">
        <Skeleton className="h-10 w-full" />
        <Skeleton className="h-10 w-full" />
      </div>
    )
  return (
    <ul aria-label="Open positions" className="divide-y divide-border">
      {positions.map((p) => (
        <PositionCard key={p.symbol} p={p} quote={quotes?.[p.symbol]?.quoteFeed} closing={closing} onClose={onClose} active={p.symbol === active} onChanged={onChanged} under={under} paused={paused} />
      ))}
    </ul>
  )
}

function PositionCard({ p, quote, closing, onClose, active, onChanged, under, paused }: Omit<Props, 'positions' | 'quotes' | 'active'> & { p: Position; quote?: Asset['quoteFeed']; active: boolean }) {
  const [asking, setAsking] = useState(false)
  const side = p.qty > 0 ? 'Long' : 'Short'
  const size = `${fmtQty(Math.abs(p.qty))} ${p.symbol}`
  return (
    <li aria-label={`${p.symbol} ${side.toLowerCase()}`} className={cx('space-y-3 px-4 py-4', active && 'bg-accent-soft/40')}>
      <div className="flex items-start justify-between gap-3">
        <Link to={`/trade/${p.symbol}`} className="flex min-h-11 min-w-0 items-center gap-2.5">
          <AssetIcon symbol={p.symbol} size={32} />
          <span className="min-w-0">
            <span className="block truncate font-mono text-[15px] font-semibold text-text">{p.symbol}</span>
            <span className="block text-[13px] text-muted">
              <span aria-hidden="true" className={cx('mr-1 text-[0.8em]', p.qty > 0 ? 'text-up' : 'text-down')}>
                {p.qty > 0 ? '▲' : '▼'}
              </span>
              {`${side}${p.perp ? ` · ${p.perp.leverage}×` : ''}`}
            </span>
          </span>
        </Link>
        <div className="shrink-0 text-right">
          <PriceChange value={p.unrealizedPnl} kind="usd" className="text-[17px] font-semibold" />
          <div className="font-mono text-[13px] text-muted tabular-nums">{fmtPct(p.unrealizedPnlPct, { sign: true })}</div>
        </div>
      </div>

      <p className="text-[13px] leading-relaxed text-muted">
        <span className="font-mono text-text tabular-nums">{size}</span> from <span className="font-mono text-text tabular-nums">{fmtPrice(p.avgPrice)}</span>, now{' '}
        <span className="font-mono text-text tabular-nums">{fmtPrice(p.markPrice)}</span>
        {quote && ` (${feedPriceLine(quote)})`}
        {p.stopped && <span className="mt-1 block text-accent-ink">This price has stopped moving, so the figures here may be wrong.</span>}
        {p.perp && <Liquidation p={p} paused={paused} />}
      </p>
      {under?.(p)}

      <div className="grid grid-cols-2 gap-2">
        <LevelEdit position={p} level="stopLoss" tile />
        <LevelEdit position={p} level="takeProfit" tile />
      </div>
      <PositionExits position={p} onChanged={onChanged} />

      {asking ? (
        <div role="group" aria-label={`Close ${p.symbol}?`} className="rounded-lg border border-down/40 p-3">
          <p className="text-[13.5px] text-text">Close all {size} at market? (paper)</p>
          <div className="mt-2.5 grid grid-cols-2 gap-2">
            <Button variant="secondary" disabled={closing != null} onClick={() => setAsking(false)}>
              Keep it
            </Button>
            <Button variant="danger" loading={closing === p.symbol} disabled={closing != null} onClick={() => onClose(p.symbol)}>
              Close now
            </Button>
          </div>
        </div>
      ) : (
        <Button variant="secondary" className="w-full" disabled={closing != null} aria-label={`Close ${p.symbol} position at market`} onClick={() => setAsking(true)}>
          Close…
        </Button>
      )}
    </li>
  )
}

const CLOSE_PCT = 5 // as the followed real positions flag it

/** How far the price can move before the account is liquidated, and whether the stop comes first. */
function Liquidation({ p, paused }: { p: Position; paused?: boolean }) {
  const at = p.perp!.liquidationPrice
  const funding = p.perp!.funding
  const paid = funding !== 0 && ` Funding so far ${fmtUsd(funding, { sign: true })}.`
  if (paused) return <span className="mt-1 block text-accent-ink">Where it would be liquidated is not known: a price in this account is missing or old.{paid}</span>
  if (at == null) return <span className="mt-1 block">No {p.symbol} price alone liquidates the account.{paid}</span>
  const away = (Math.abs(p.markPrice - at) / p.markPrice) * 100
  const late = p.stopLoss != null && (p.qty > 0 ? p.stopLoss <= at : p.stopLoss >= at)
  return (
    <>
      <span className="mt-1 block">
        <span className={cx('font-medium', away < CLOSE_PCT ? 'text-down' : 'text-text')}>
          Liquidation {fmtPct(away, { decimals: 1 })} away
        </span>{' '}
        at {fmtPrice(at)}.{paid}
      </span>
      {late && <span className="mt-1 block text-down">Liquidation comes before this stop, so it would not protect you.</span>}
    </>
  )
}
