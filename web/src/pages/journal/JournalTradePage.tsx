import { useState, type ReactNode } from 'react'
import { Link, useParams } from 'react-router'
import { AssetIcon } from '../../components/ui/AssetIcon'
import { Badge } from '../../components/ui/Badge'
import { Card, CardHeader } from '../../components/ui/Card'
import { IconChevron } from '../../components/ui/icons'
import { PriceChange } from '../../components/ui/PriceChange'
import { Skeleton } from '../../components/ui/Spinner'
import { fmtDate, fmtPct, fmtPrice, fmtQty, fmtUsd } from '../../lib/format'
import { excursionReason, flagLabel, fmtHold, fmtR, journal, sourceLabel, useRead, type JournalFill, type JournalTrade } from '../../lib/journal'
import { ExitCard } from './Exit'
import { SureOnTrade } from './HowSure'
import { NoteForm } from './NoteForm'
import { AccountBadge, Failed } from './parts'
import { TradeChart } from './TradeChart'

/** /journal/trades/:id: one round trip, from the first fill to the last, with the user's notes on it. */
export function JournalTradePage() {
  const { id = '' } = useParams()
  return <Page key={id} id={id} />
}

function Page({ id }: { id: string }) {
  const read = useRead(id, (signal) => journal.trade(id, signal), 'This trade could not be loaded.')
  const [setups, setSetups] = useState<string[]>()
  const v = read.value
  const t = v?.trade
  return (
    <div className="mx-auto max-w-5xl px-4 py-6 md:px-8 md:py-8">
      <Link to={id.startsWith('r_') ? '/journal?account=real' : '/journal'} className="mb-3 inline-flex min-h-11 items-center gap-1 text-[13.5px] text-muted hover:text-text">
        <IconChevron size={16} className="rotate-180" /> Journal
      </Link>
      {!v || !t ? (
        <>
          <h1 className="sr-only">Trade</h1>
          {read.error ? <Failed onRetry={read.reload}>{read.error}</Failed> : <Skeleton className="h-96 w-full" />}
        </>
      ) : (
        <>
          <Head trade={t} />
          <Card className="p-3 sm:p-5">
            <TradeChart trade={t} fills={v.fills} />
            <Excursion trade={t} />
          </Card>
          {t.status === 'closed' && <ExitCard trade={t} />}
          <Card className="mt-6">
            <CardHeader title={t.status === 'open' ? 'Your notes, while it is open' : 'Your notes'} />
            <div className="px-5 pb-5">
              <SureOnTrade trade={t} onSaved={(trade) => read.setValue({ ...v, trade: { ...t, sure: trade.sure, sureUntil: trade.sureUntil } })} />
              <NoteForm trade={t} setups={setups ?? v.setups} onSetups={setSetups} onSaved={(trade) => read.setValue({ ...v, trade: { ...trade, excursion: trade.excursion.status === 'measured' ? trade.excursion : t.excursion } })} />
            </div>
          </Card>
          <Facts trade={t} />
          <Fills fills={v.fills} />
        </>
      )}
    </div>
  )
}

function Head({ trade: t }: { trade: JournalTrade }) {
  return (
    <header className="mb-6">
      <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
        <div className="flex min-w-0 items-center gap-3">
          <AssetIcon symbol={t.symbol} size={40} />
          <div className="min-w-0">
            <h1 className="font-display text-[28px] leading-tight font-medium md:text-[34px]">{t.symbol} {t.side}</h1>
            <div className="mt-1 flex flex-wrap items-center gap-2">
              <AccountBadge account={t.account} venue={t.venue} />
              {t.status === 'open' && <Badge tone="accent">Open</Badge>}
              {t.status === 'partial' && <Badge tone="outline">Over</Badge>}
              {t.partial && <Badge tone="outline">Fills missing</Badge>}
              {t.beforeReset && <Badge tone="outline">Before a reset</Badge>}
              <span className="text-[13px] text-muted">{fmtDate(t.openedAt, { time: true })}{t.closedAt ? ` to ${fmtDate(t.closedAt, { time: true })}` : ''}</span>
            </div>
          </div>
        </div>
        <div className="sm:text-right">
          {t.status === 'reset' ? (
            <p className="text-sm text-muted">The account was reset while this was open, so it has no result.</p>
          ) : t.status === 'partial' ? (
            <p className="text-sm text-muted">Result not known</p>
          ) : (
            <>
              <PriceChange value={t.pnl} kind="usd" className="text-[26px] font-semibold" />
              <p className="text-[13px] text-muted">{t.status === 'open' ? 'booked so far, after costs' : `after costs${t.r != null ? ` · ${fmtR(t.r)}` : ''}`}</p>
            </>
          )}
        </div>
      </div>
      {missing(t).length > 0 && <ul aria-label="What is missing" className="mt-4 space-y-1 text-[13px] leading-relaxed text-muted">{missing(t).map((m) => <li key={m}>{m}</li>)}</ul>}
      {t.flags.length > 0 && (
        <ul aria-label="Worth a look" className="mt-4 flex flex-wrap gap-2">
          {t.flags.map((f) => <li key={f} className="rounded-lg bg-surface-2 px-2.5 py-1.5 text-[12.5px] text-text">{flagLabel(f)}</li>)}
        </ul>
      )}
    </header>
  )
}

/** What a real account's fills leave open about this trade. */
const missing = (t: JournalTrade) =>
  [
    t.status === 'partial' ? 'This position is over, but Foretrade doesn’t have all of its fills. What is below is only the part it knows, and none of it counts in your statistics.' : t.partial ? 'Part of this position is older than the fills Foretrade has. What is below is only the part it knows.' : '',
    t.feesMissing ? 'Some fees were paid in another coin. They are listed with the fills and are not in the result.' : '',
    t.fundingMissing ? 'What funding cost isn’t known, so it is not in the result.' : '',
  ].filter(Boolean)

/** The furthest the price went each way, on one line with the entry in the middle and where the trade ended. */
function Excursion({ trade: t }: { trade: JournalTrade }) {
  const x = t.excursion
  if (x.status !== 'measured' || x.bestPct == null || x.worstPct == null)
    return <p className="mt-4 border-t border-border pt-4 text-[13px] leading-relaxed text-muted">Best and worst moment: {excursionReason(x)}.</p>
  const span = Math.max(x.bestPct, -x.worstPct, 0.01)
  const at = (pct: number) => 50 + (Math.min(Math.max(pct / span, -1), 1) * 50)
  const end = t.exit == null ? null : ((t.side === 'long' ? 1 : -1) * (t.exit - t.entry) / t.entry) * 100
  const r = (v: number | null) => (v == null ? '' : ` (${fmtR(v)})`)
  return (
    <div className="mt-4 border-t border-border pt-4">
      <div className="flex justify-between gap-4 text-[13px]">
        <span className="text-muted">Worst <span className="font-mono text-text">{fmtPct(x.worstPct, { sign: true })}{r(x.worstR)}</span></span>
        <span className="text-right text-muted">Best <span className="font-mono text-text">{fmtPct(x.bestPct, { sign: true })}{r(x.bestR)}</span></span>
      </div>
      <div aria-hidden="true" className="relative mt-2 h-3 rounded-full bg-surface-2">
        <span className="absolute inset-y-0.5 rounded-l-full bg-down/45" style={{ left: `${at(x.worstPct)}%`, right: '50%' }} />
        <span className="absolute inset-y-0.5 rounded-r-full bg-up/45" style={{ left: '50%', right: `${100 - at(x.bestPct)}%` }} />
        <span className="absolute -inset-y-0.5 left-1/2 w-px bg-muted" />
        {end != null && <span className="absolute -inset-y-1 w-1 -translate-x-1/2 rounded-full bg-ink" style={{ left: `${at(end)}%` }} />}
      </div>
      <p className="mt-2 text-[12.5px] leading-relaxed text-muted">
        How far the price went against you and for you from your average entry, before costs.
        {end != null && ` It ended at ${fmtPct(end, { sign: true })} (the tall mark)${x.keptPct != null && x.keptPct > 0 ? `: ${fmtPct(Math.min(x.keptPct, 100), { decimals: 0 })} of the best move kept` : ''}.`}
        {` Read from ${x.bar} candles, so a spike in the first or last minutes can be missing.`}
      </p>
    </div>
  )
}

function Facts({ trade: t }: { trade: JournalTrade }) {
  const moves = [t.stopMoves.closer && `${t.stopMoves.closer}× closer`, t.stopMoves.further && `${t.stopMoves.further}× further away`, t.stopMoves.removed && `${t.stopMoves.removed}× removed`].filter(Boolean).join(', ')
  const rows: [string, ReactNode][] = [
    ['Average in', fmtPrice(t.entry)],
    ['Average out', fmtPrice(t.exit)],
    ['Largest size', `${fmtQty(t.qty)} · ${fmtUsd(t.notional)}`],
    ['Leverage', t.leverage == null ? (t.account === 'real' ? 'Not known' : 'None set') : `${fmtQty(t.leverage)}x`],
    ['Held', t.status === 'partial' ? 'Not known' : fmtHold(t.holdSec)],
    ['Result on size', t.status === 'reset' || t.status === 'partial' ? '—' : fmtPct(t.pnlPct, { sign: true })],
    ['Before costs', t.status === 'partial' ? '—' : fmtUsd(t.gross, { sign: true })],
    ['Fees', t.feesMissing ? `${fmtUsd(t.fees)} and another coin` : fmtUsd(t.fees)],
    ['Funding', t.fundingMissing ? 'Not known' : t.funding ? `${fmtUsd(Math.abs(t.funding))} ${t.funding < 0 ? 'paid' : 'received'}` : fmtUsd(0)],
    ['First stop', t.stop != null ? `${fmtPrice(t.stop)}${t.stopFrom === 'plan' ? ' (your plan)' : t.stopFrom === 'later' ? ' (set later)' : ''}` : t.stopsKnown ? 'None' : 'Not recorded'],
    ['One R', t.riskUsd != null ? fmtUsd(t.riskUsd) : '—'],
    ['Stop moved', moves || (t.stopsKnown ? 'No' : 'Not recorded')],
    ['Opened by', sourceLabel(t.source)],
    ['Closed by', t.exitSource ? sourceLabel(t.exitSource) : '—'],
  ]
  return (
    <Card className="mt-6">
      <CardHeader title="The facts" />
      <dl className="grid grid-cols-1 gap-x-8 px-5 pb-5 sm:grid-cols-2">
        {rows.map(([k, val]) => (
          <div key={k} className="flex items-baseline justify-between gap-4 border-b border-border py-2.5 text-[13.5px]">
            <dt className="text-muted">{k}</dt>
            <dd className="text-right font-mono text-[13px] text-text tabular-nums">{val}</dd>
          </div>
        ))}
      </dl>
      <p className="px-5 pb-5 text-[12.5px] leading-relaxed text-muted">One R is what you stood to lose at the first stop. It lets you compare a small trade with a large one.</p>
    </Card>
  )
}

function Fills({ fills }: { fills: JournalFill[] }) {
  return (
    <Card className="mt-6 overflow-hidden">
      <CardHeader title={fills.length === 1 ? '1 fill' : `${fills.length} fills`} />
      <ul className="divide-y divide-border border-t border-border">
        {fills.map((f, i) => (
          <li key={f.id + i} className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 px-5 py-3 text-[13.5px]">
            <span><span className="font-medium">{f.side === 'buy' ? 'Bought' : 'Sold'}</span> <span className="font-mono text-[13px] tabular-nums">{fmtQty(f.qty)} at {fmtPrice(f.price)}</span></span>
            <span className="text-[12.5px] text-muted">{fmtDate(f.at, { time: true })} · {sourceLabel(f.source)} · fee {f.feeOther || fmtUsd(f.fee)}</span>
            {f.note && <span className="w-full text-[12.5px] break-words text-muted">{f.note}</span>}
          </li>
        ))}
      </ul>
    </Card>
  )
}
