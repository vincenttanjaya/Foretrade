import { useState } from 'react'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { Card } from '../../components/ui/Card'
import { cx } from '../../lib/cx'
import { fmtDate, fmtPct, fmtQty, fmtUsd } from '../../lib/format'
import { EXCHANGES, isRead, needsKey, shortAddress, type LiveAccount } from '../../lib/live'
import { RealBadge } from './PositionCard'
import type { Freshness } from './words'

const KIND = { ...EXCHANGES, manual: 'By hand', import: 'From a file' }

export function AccountCard({ a, fresh, keyNote, onManage, onKey, onRemove }: {
  a: LiveAccount
  fresh: Freshness | null
  keyNote: string
  onManage: () => void
  onKey: () => void
  onRemove: () => void
}) {
  const [open, setOpen] = useState(false)
  const settings = [...new Set(a.positions.map((p) => p.leverage).filter((x) => x != null))].sort((x, y) => x - y)
  const { history: h } = a
  return (
    <Card role="region" aria-label={`Real account ${a.label}`} className="p-4 sm:p-5">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <h3 className="truncate font-display text-[19px] leading-snug font-medium">{a.label}</h3>
          <div className="mt-1 flex flex-wrap items-center gap-1.5">
            <RealBadge />
            <Badge>{KIND[a.venue]}</Badge>
            {a.address && (
              <span className="font-mono text-xs text-muted" title={a.address}>
                {shortAddress(a.address)}
              </span>
            )}
          </div>
        </div>
        <Button variant="ghost" className="-mt-1 -mr-2 min-h-11" aria-expanded={open} onClick={() => setOpen(!open)}>
          Manage<span className="sr-only"> {a.label}</span>
        </Button>
      </div>
      {fresh && (
        <p role={fresh.stale ? 'status' : undefined} className={cx('mt-2 text-[13px] leading-relaxed', fresh.stale ? 'font-medium text-down' : 'text-muted')}>
          {fresh.text}
        </p>
      )}
      {a.problem.startsWith('key_') && (
        <Button variant="secondary" className="mt-3 min-h-11" onClick={onKey}>
          Enter a new key<span className="sr-only"> for {a.label}</span>
        </Button>
      )}
      <dl className={cx('mt-4 grid grid-cols-2 gap-x-4 gap-y-3.5', fresh?.stale && 'opacity-70')}>
        <Number label={a.estimated ? 'Equity, estimated' : 'Equity'} value={fmtUsd(a.equity)} sub={a.equity == null && a.estimated ? 'add the balance to see it' : undefined} />
        <Number
          label="Open profit"
          value={fmtUsd(a.unrealizedPnl, { sign: true })}
          tone={a.unrealizedPnl == null || Math.abs(a.unrealizedPnl) < 0.005 ? '' : a.unrealizedPnl > 0 ? 'text-up' : 'text-down'}
        />
        <Number
          label="Real leverage"
          value={a.effectiveLeverage == null ? '—' : `${a.effectiveLeverage.toFixed(1)}×`}
          sub={settings.length ? `positions are set to ${settings.map((x) => `${fmtQty(x)}×`).join(', ')}` : a.positions.length ? undefined : 'nothing open'}
        />
        <Number
          label={a.estimated ? 'Margin used up, estimated' : 'Margin used up'}
          value={fmtPct(a.marginRatioPct, { decimals: 1 })}
          sub="liquidation at 100%"
          tone={(a.marginRatioPct ?? 0) >= 70 ? 'text-down' : ''}
        />
        {a.fundingPerDay != null && (
          <Number label="Funding a day" value={fmtUsd(a.fundingPerDay, { sign: true })} sub={a.fundingPerDay < 0 ? 'you pay, at the current rates' : 'you receive, at the current rates'} />
        )}
      </dl>
      {isRead(a.venue) && a.syncedAt && !h.complete && (
        <p className="mt-3 text-[13px] text-muted">
          {h.limited ? `This account trades more than Foretrade follows: its newest trades after ${fmtDate(h.last)} are missing.` : 'Reading your past trades. This takes a few minutes.'}
        </p>
      )}
      {open && (
        <div className="mt-4 border-t border-border pt-4">
          <p className="text-[13px] leading-relaxed text-muted">
            {h.fills ? `${h.fills.toLocaleString('en-US')} trades stored, ${fmtDate(h.first)} to ${fmtDate(h.last)}.` : 'No trades stored yet.'}
            {a.balance != null && ` Balance ${fmtUsd(a.balance)}, from what you stated on ${fmtDate(a.balanceAt)}.`}
          </p>
          {keyNote && <p className="mt-2 text-[13px] leading-relaxed text-muted">{keyNote}</p>}
          <div className="mt-3 flex flex-wrap gap-2">
            <Button variant="secondary" className="min-h-11" onClick={onManage}>
              {isRead(a.venue) ? 'Rename' : 'Name and balance'}
            </Button>
            {needsKey(a.venue) && (
              <Button variant="secondary" className="min-h-11" onClick={onKey}>
                Replace the key
              </Button>
            )}
            <Button variant="danger" className="min-h-11" onClick={onRemove}>
              Remove account
            </Button>
          </div>
        </div>
      )}
    </Card>
  )
}

function Number({ label, value, sub, tone }: { label: string; value: string; sub?: string; tone?: string }) {
  return (
    <div className="min-w-0">
      <dt className="text-[13px] text-muted">{label}</dt>
      <dd className={cx('mt-0.5 text-lg leading-tight font-semibold tabular-nums', tone)}>
        {value}
        {sub && <span className="mt-0.5 block text-xs font-normal text-muted">{sub}</span>}
      </dd>
    </div>
  )
}
