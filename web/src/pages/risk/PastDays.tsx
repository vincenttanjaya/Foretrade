import { useState } from 'react'
import { IconAlert, IconCheck, IconChevron, IconInfo } from '../../components/ui/icons'
import { Tabs } from '../../components/ui/Tabs'
import { cx } from '../../lib/cx'
import { fmtPct } from '../../lib/format'
import type { RiskHistory, RiskPast } from '../../lib/risk'
import { ending, share, usd, when } from './words'

const VIEWS = [
  { value: 'worstDays', label: 'Days', none: 'No day in this time would have cost anything.' },
  { value: 'worstWeeks', label: 'Weeks', none: 'No week in this time would have cost anything.' },
  { value: 'worstGaps', label: 'While closed', none: 'No night or weekend in this time would have cost anything.' },
] as const
type View = (typeof VIEWS)[number]['value']

/** The dearest past days, weeks and closures as bars of what they would have cost; a tap says what moved. */
export function PastDays({ past }: { past: RiskHistory }) {
  const [view, setView] = useState<View>('worstDays')
  const rows = past[view]
  const most = Math.max(...rows.map((r) => -r.pnl), 1e-9)
  return (
    <section aria-label="Worst past days">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-[13px] font-medium text-text">What it would have cost, positions as now</h3>
        <Tabs aria-label="Length" size="sm" value={view} onChange={setView} items={VIEWS} />
      </div>
      {view === 'worstGaps' && <p className="mt-2 text-[13px] leading-relaxed text-muted">From the last price before a market closed to the first one after. No stop works in between.</p>}
      {rows.length === 0 ? (
        <p className="mt-3 text-[13.5px] text-muted">{VIEWS.find((v) => v.value === view)!.none}</p>
      ) : (
        <ol className="mt-2 divide-y divide-border">
          {rows.map((r) => (
            <PastRow key={`${view} ${r.from} ${r.weekend}`} past={r} most={most} />
          ))}
        </ol>
      )}
    </section>
  )
}

function PastRow({ past: p, most }: { past: RiskPast; most: number }) {
  const dead = p.fate === 'liquidated'
  return (
    <li>
      <details className="group">
        <summary className="cursor-pointer list-none rounded-md py-3 [&::-webkit-details-marker]:hidden">
          <span className="flex items-baseline justify-between gap-3">
            <span className="text-[14px] font-medium text-text">{when(p)}</span>
            <span className="flex shrink-0 items-baseline gap-2 font-mono text-[13.5px] tabular-nums">
              <span className="font-medium text-text">{usd(p.pnl)}</span>
              {p.equityPct != null && <span className="w-14 text-right text-muted">{share(p.equityPct)}</span>}
              <IconChevron size={14} className="self-center text-muted transition-transform group-open:rotate-90" />
            </span>
          </span>
          <span aria-hidden="true" className="mt-1.5 block h-2 w-full">
            <span className={cx('block h-full rounded-r-[4px]', dead ? 'bg-down' : 'bg-accent-ink')} style={{ width: `${Math.max((-p.pnl / most) * 100, 1)}%` }} />
          </span>
          <Ending past={p} className="mt-1.5" />
        </summary>
        <Moves past={p} />
      </details>
    </li>
  )
}

/** How the account ends it: an icon and a sentence, never a colour alone. */
export function Ending({ past: p, className }: { past: RiskPast; className?: string }) {
  const text = ending(p)
  if (!text) return null
  const Icon = p.fate === 'liquidated' || p.fate === 'maybe' ? IconAlert : p.fate === 'kept' ? IconCheck : IconInfo
  return (
    <span className={cx('flex items-start gap-1.5 text-[13px] leading-snug', p.fate === 'liquidated' ? 'text-down' : 'text-muted', className)}>
      <Icon size={14} className="mt-0.5 shrink-0" />
      <span>{text}</span>
    </span>
  )
}

/** What each position did, the dearest first. */
export function Moves({ past: p }: { past: RiskPast }) {
  return (
    <div className="pb-3">
      <table className="w-full text-[13px]">
        <thead className="sr-only">
          <tr>
            <th scope="col">Position</th>
            <th scope="col">Move</th>
            <th scope="col">Result</th>
          </tr>
        </thead>
        <tbody>
          {p.moves.map((m) => (
            <tr key={m.symbol}>
              <th scope="row" className="py-1 text-left font-normal text-text">
                {m.symbol}
              </th>
              <td className="py-1 text-right font-mono text-[12.5px] text-muted tabular-nums">{fmtPct(m.movePct, { sign: true, decimals: 1 })}</td>
              <td className="w-28 py-1 text-right font-mono text-[12.5px] text-text tabular-nums">{usd(m.pnl)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {p.missing.length > 0 && (
        <p className="mt-1 text-[12.5px] leading-snug text-muted">
          Not listed then, counted as unmoved: {p.missing.join(', ')} ({share(p.missingPct)} of the size).
        </p>
      )}
      {p.fate !== 'liquidated' && p.needLow > 0 && (
        <p className="mt-1 text-[12.5px] leading-snug text-muted">With every position at its worst price of the day at the same moment it would have been short of {usd(p.needLow)}.</p>
      )}
    </div>
  )
}
