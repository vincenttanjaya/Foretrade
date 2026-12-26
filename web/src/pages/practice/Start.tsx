import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { PageHeader } from '../../components/layout/AppShell'
import { Button } from '../../components/ui/Button'
import { Card, CardHeader } from '../../components/ui/Card'
import { IconAlert, IconPractice } from '../../components/ui/icons'
import { LoadMore } from '../../components/ui/LoadMore'
import { Skeleton } from '../../components/ui/Spinner'
import { Stat } from '../../components/ui/Stat'
import { Tabs } from '../../components/ui/Tabs'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtPct } from '../../lib/format'
import type { Range } from '../../lib/journal'
import { LENGTHS, MARKETS, practice, SIZES, type BarSize, type Done, type Market, type PracticeStats, type Round } from '../../lib/practice'
import { day } from './Score'

const pct = (n: number) => fmtPct(n, { sign: true, decimals: 1 })
const share = (n: number) => fmtPct(n, { decimals: 0 })

/** "between −2.0% and +12.0%", or why there is no range. */
export const between = (r: Range | null, f: (n: number) => string) => (!r ? undefined : r.low == null || r.high == null ? 'too few for a range' : `likely ${f(r.low)} to ${f(r.high)}`)

/** The practice page without an open round: start one, and how the finished ones went. */
export function Start({ stats, onStart }: { stats: PracticeStats; onStart: (r: Round) => void }) {
  const [market, setMarket] = useState<Market>('surprise')
  const [barSize, setBarSize] = useState<BarSize>('1d')
  const [bars, setBars] = useState('60')
  const [realPrices, setReal] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function begin() {
    setBusy(true)
    setError('')
    try {
      onStart((await practice.start({ market, barSize, bars: Number(bars), realPrices })).round)
    } catch (err) {
      setError(errorMessage(err, 'The round could not be started. Try again.'))
      setBusy(false)
    }
  }

  return (
    <div>
      <PageHeader title="Practice on past charts" subtitle="A real stretch of history, without its name or its dates. You see one bar at a time and trade it. At the end you learn what it was and how you did." />
      <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)] lg:items-start">
        <Card className="space-y-5 p-5">
          <Choice label="Market">
            <Tabs aria-label="Market" value={market} onChange={setMarket} items={MARKETS.map(([value, label]) => ({ value, label }))} className="grid! w-full grid-cols-2 sm:grid-cols-4" />
          </Choice>
          <Choice label="One bar is">
            <Tabs aria-label="Bar size" value={barSize} onChange={setBarSize} items={SIZES.map(([value, label]) => ({ value, label }))} className="grid! w-full grid-cols-3" />
          </Choice>
          <Choice label="Bars to play">
            <Tabs aria-label="Bars to play" value={bars} onChange={setBars} items={LENGTHS.map(String)} className="grid! w-full grid-cols-3" />
          </Choice>
          <label className="flex min-h-11 cursor-pointer items-start gap-3 text-[14px]">
            <input type="checkbox" checked={realPrices} onChange={(e) => setReal(e.target.checked)} className="mt-1 size-4 shrink-0 accent-[var(--accent)]" />
            <span>
              Show the real prices
              <span className="block text-[13px] text-muted">{realPrices ? 'You may recognise the market by its price.' : 'Off: prices start at 100, so they give nothing away.'}</span>
            </span>
          </label>
          {error && (
            <p role="alert" className="flex items-start gap-2 text-sm text-down">
              <IconAlert size={16} className="mt-0.5 shrink-0" />
              {error}
            </p>
          )}
          <Button size="lg" className="w-full" loading={busy} onClick={() => void begin()}>
            {busy ? 'Looking for a stretch' : 'Start a round'}
          </Button>
          <p className="text-[12.5px] leading-relaxed text-muted">You get $10,000 of practice money for the round. It never touches your paper account, your journal or a real trade.</p>
        </Card>
        <Record stats={stats} />
      </div>
      {stats.rounds > 0 && <History />}
    </div>
  )
}

function Choice({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div>
      <div className="mb-1.5 text-[13px] font-medium text-text">{label}</div>
      {children}
    </div>
  )
}

function Record({ stats: s }: { stats: PracticeStats }) {
  if (!s.traded)
    return (
      <Card className="flex items-start gap-4 p-5">
        <span className="grid size-10 shrink-0 place-items-center rounded-full bg-accent-soft text-accent-ink">
          <IconPractice size={19} />
        </span>
        <div className="text-[14px] leading-relaxed text-muted">
          <h2 className="font-display text-[18px] font-medium text-text">{s.rounds ? 'No round with a trade yet' : 'No rounds yet'}</h2>
          <p className="mt-1">Set a stop before you enter. The score shows whether you did, what you risked, and whether leverage helped or hurt.</p>
        </div>
      </Card>
    )
  const d = s.disciplined
  return (
    <Card>
      <CardHeader title="Your rounds so far" label={`${s.traded} with a trade${s.rounds > s.traded ? `, ${s.rounds - s.traded} without` : ''}`} />
      <div className="px-5 pb-5">
        {s.notes[0] && <p className={cx('mb-4 rounded-lg px-3 py-2 text-[13px] leading-relaxed', s.early ? 'bg-accent-soft text-accent-ink' : 'bg-surface-2 text-muted')}>{s.notes[0]}</p>}
        <div className="grid grid-cols-2 gap-x-5 gap-y-5">
          <Stat label="Average result" value={s.average ? pct(s.average.value) : '—'} sub={between(s.average, pct)} />
          <Stat label="Rounds that won" value={s.won ? share(s.won.value) : '—'} sub={between(s.won, share)} />
          <Stat label="Against holding" value={s.againstHold ? pct(s.againstHold.value) : '—'} sub={between(s.againstHold, pct)} />
          <Stat label="What leverage added" value={s.againstOne ? pct(s.againstOne.value) : '—'} sub={between(s.againstOne, pct)} />
          <Stat label="Deepest drop" value={fmtPct(-(s.worstPct ?? 0) || 0, { decimals: 1 })} sub={s.liquidated ? `${s.liquidated} liquidated` : 'never liquidated'} />
          {d && <Stat label="Discipline held" value={`${d.held} of ${d.held + d.broken}`} sub={d.held && d.broken ? `${pct(d.avgHeld!.value)} when held, ${pct(d.avgBroken!.value)} when not` : undefined} />}
        </div>
        {s.notes.slice(1).map((n) => (
          <p key={n} className="mt-4 text-[12.5px] leading-relaxed text-muted">{n}</p>
        ))}
      </div>
    </Card>
  )
}

function History() {
  const [rows, setRows] = useState<Done[] | null>(null)
  const [cursor, setCursor] = useState('')
  const [busy, setBusy] = useState(true)
  const [error, setError] = useState('')
  const load = (signal?: AbortSignal) => {
    setBusy(true)
    setError('')
    practice.rounds(cursor || undefined, signal).then(
      (page) => {
        if (signal?.aborted) return
        setRows((old) => [...(old ?? []), ...page.rounds])
        setCursor(page.nextCursor)
        setBusy(false)
      },
      (err) => {
        if (signal?.aborted) return
        setError(errorMessage(err, 'The rounds could not be loaded.'))
        setBusy(false)
      },
    )
  }
  useEffect(() => {
    const ctrl = new AbortController()
    load(ctrl.signal)
    return () => ctrl.abort()
  }, [])

  return (
    <Card className="mt-4">
      <CardHeader title="Past rounds" />
      {!rows && !error && <Skeleton className="mx-5 mb-5 h-24" />}
      <ul className="divide-y divide-border border-t border-border">
        {rows?.map((r) => (
          <li key={r.id}>
            <Link to={`/practice/${r.id}`} className="flex min-h-14 flex-wrap items-center gap-x-4 gap-y-0.5 px-5 py-2.5 text-[13.5px] transition-colors hover:bg-surface-2">
              <span className="min-w-0 flex-1">
                <span className="block truncate font-medium text-text">{r.name}</span>
                <span className="block truncate text-[12.5px] text-muted">
                  {r.from ? day(r.from) : r.symbol}, {r.bars} of {r.barsTotal} bars, {r.trades === 1 ? '1 trade' : `${r.trades} trades`}
                  {r.liquidations > 0 && ', liquidated'}
                  {r.disciplined === false && ', discipline broke'}
                </span>
              </span>
              <span className="text-right">
                <span className={cx('block font-mono tabular-nums', r.returnPct > 0 ? 'text-up' : r.returnPct < 0 ? 'text-down' : 'text-text')}>{pct(r.returnPct)}</span>
                <span className="block text-[12px] text-muted">holding {pct(r.holdPct)}</span>
              </span>
            </Link>
          </li>
        ))}
      </ul>
      <LoadMore older={{ more: !!cursor || (!rows && !!error), busy, error, load: () => load() }} />
    </Card>
  )
}
