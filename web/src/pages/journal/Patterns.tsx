import { useState } from 'react'
import { Badge, type BadgeTone } from '../../components/ui/Badge'
import { Card, CardHeader } from '../../components/ui/Card'
import { Select } from '../../components/ui/Input'
import { PriceChange } from '../../components/ui/PriceChange'
import { Skeleton } from '../../components/ui/Spinner'
import { fmtPct, fmtUsd } from '../../lib/format'
import { fmtR, groupKey, GROUPS, journal, MIN_TRADES, useRead, type Account, type Group, type JournalTrade, type Pattern, type Stats } from '../../lib/journal'
import { ExitPanel } from './Exit'
import { EarlyNote, Filters, useFilter } from './figures'
import { HowSureYouWere } from './HowSure'
import { Cited, Failed, RangeBar } from './parts'

const VERDICT: Record<Pattern['verdict'], string> = { early: 'Too early to tell', unclear: 'Not clear', clear: 'Clear' }
const badge = (p: Pattern): [string, BadgeTone] => (p.verdict !== 'clear' ? [VERDICT[p.verdict], 'outline'] : p.tone === 'good' ? ['Working for you', 'up'] : ['Costing you', 'down'])

/** The habits looked for, clear ones first, each with the evidence it rests on. */
export function PatternList({ patterns, known }: { patterns: Pattern[]; known: Map<string, JournalTrade> }) {
  const order = { clear: 0, unclear: 1, early: 2 }
  return (
    <ul className="grid gap-4 md:grid-cols-2">
      {[...patterns].sort((a, b) => order[a.verdict] - order[b.verdict]).map((p) => {
        const [label, tone] = badge(p)
        return (
          <li key={p.id} className="card flex flex-col p-5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <Badge tone={tone}>{label}</Badge>
              <span className="font-mono text-[11.5px] text-muted">{p.n} {p.n === 1 ? 'trade' : 'trades'}</span>
            </div>
            <h3 className="mt-3 font-display text-[19px] leading-snug font-medium text-text">{p.title}</h3>
            <ul className="mt-2 space-y-1.5 text-[13.5px] leading-relaxed text-muted">{p.evidence.map((e) => <li key={e}>{e}</li>)}</ul>
            {p.verdict !== 'early' && <Cited ids={p.trades.slice(0, 3)} known={known} />}
          </li>
        )
      })}
    </ul>
  )
}

export function Patterns({ account, all, revision }: { account: Account; all: Stats; revision: number }) {
  const f = useFilter(account)
  const read = useRead(JSON.stringify(f.filter) + revision + all.measuring, (signal) => (f.active ? journal.stats(f.filter, signal) : Promise.resolve(all)), 'The figures could not be loaded.')
  const names = useRead(`${account}:${revision}`, (signal) => journal.trades({ account, limit: 200 }, signal), '') // only to name the trades cited
  const s = f.active ? read.value : all
  const [by, setBy] = useState('setup')
  if (!s) return read.error ? <Failed onRetry={read.reload}>{read.error}</Failed> : <Skeleton className="h-72 w-full" />
  const known = new Map(names.value?.trades.map((t) => [t.id, t]))
  const group = s.groups.find((g) => g.by === by)
  return (
    <div aria-busy={read.stale}>
      <Filters all={all} f={f} />
      <EarlyNote n={s.trades} />
      <h2 className="mb-1 font-display text-2xl font-medium">Your habits</h2>
      <p className="mb-4 max-w-3xl text-[13.5px] leading-relaxed text-muted">Measured on the trades you opened yourself, not on those of an autopilot, an alert or a copy plan. "Clear" means the sample leaves little room for chance.</p>
      <PatternList patterns={s.patterns} known={known} />
      <ExitPanel filter={f.filter} revision={revision} known={known} />
      <HowSureYouWere c={s.sure} account={account} />
      <Card className="mt-8 overflow-hidden">
        <CardHeader title="Where your results come from" />
        <div className="px-5 pb-4">
          <Select aria-label="Break down by" className="h-11 sm:max-w-72" value={by} onChange={(e) => setBy(e.target.value)}>
            {Object.entries(GROUPS).map(([id, g]) => <option key={id} value={id}>{g.label}</option>)}
          </Select>
        </div>
        {group && <Breakdown group={group} />}
        <p className="border-t border-border px-5 py-4 text-[12.5px] leading-relaxed text-muted">
          The bar is the range the sample leaves open and the dot is what happened. Look at enough groups and some will look good or bad by luck alone, so trust a group only when it has {MIN_TRADES} trades or more and the reason makes sense to you.
        </p>
      </Card>
    </div>
  )
}

function Breakdown({ group }: { group: Group }) {
  if (!group.rows.length) return <p className="px-5 pb-5 text-sm text-muted">No closed trade to break down.</p>
  return (
    <ul className="divide-y divide-border border-t border-border">
      {group.rows.map((r) => {
        const x = r.expectancy
        return (
          <li key={r.key} className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-2 px-5 py-3.5 md:grid-cols-[minmax(0,2fr)_minmax(0,3fr)_minmax(0,3fr)_7rem]">
            <div className="min-w-0">
              <div className="text-sm font-medium break-words text-text">{groupKey(group.by, r.key)}</div>
              <div className="text-[12.5px] text-muted">{r.trades} {r.trades === 1 ? 'trade' : 'trades'}{r.early && ' · too few to judge'}</div>
            </div>
            <div className="text-right md:order-last"><PriceChange value={r.pnl} kind="usd" className="text-sm font-medium" /></div>
            <div className="col-span-2 md:col-span-1">
              <div className="mb-1 text-[12.5px] text-muted">Won {fmtPct(r.winRate.value, { decimals: 0 })}, likely {fmtPct(r.winRate.low, { decimals: 0 })} to {fmtPct(r.winRate.high, { decimals: 0 })}</div>
              <RangeBar range={r.winRate} min={0} max={100} mid={50} />
            </div>
            <p className="col-span-2 text-[12.5px] leading-relaxed text-muted md:col-span-1">
              Average {fmtUsd(x.value, { sign: true })} a trade{x.low != null ? `, likely ${fmtUsd(x.low)} to ${fmtUsd(x.high)}` : ''}
              {r.avgR != null && ` · ${fmtR(r.avgR)} on ${r.rTrades} with a stop`}
            </p>
          </li>
        )
      })}
    </ul>
  )
}
