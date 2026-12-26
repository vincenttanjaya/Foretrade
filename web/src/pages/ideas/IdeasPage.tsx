import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link, useSearchParams } from 'react-router'
import { PageHeader } from '../../components/layout/AppShell'
import { AssetIcon } from '../../components/ui/AssetIcon'
import { Button } from '../../components/ui/Button'
import { EmptyState } from '../../components/ui/EmptyState'
import { IconAlert, IconCheck, IconPlus, IconSignal } from '../../components/ui/icons'
import { Input, Select } from '../../components/ui/Input'
import { LoadMore } from '../../components/ui/LoadMore'
import { Skeleton } from '../../components/ui/Spinner'
import { Sparkline } from '../../components/ui/Sparkline'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtPct } from '../../lib/format'
import { fmtDay, fmtLocal, fmtTimes, valueApi, type Idea, type IdeaBoard, type IdeaQuery, type IdeaRecord } from '../../lib/value'
import { IdeasTabs } from './IdeasTabs'
import { FitBadge, Fold, PartAnswer, QUESTIONS } from './parts'
import { useSave } from './useSave'

const PAGE = 30
const VIEWS = [
  { key: 'ideas', label: 'Ideas', count: (b: IdeaBoard) => b.counts.fits + b.counts.fits_warnings + b.counts.close },
  { key: 'no', label: 'Do not fit', count: (b: IdeaBoard) => b.counts.no },
  { key: 'not_enough', label: 'Not enough data', count: (b: IdeaBoard) => b.counts.not_enough },
  { key: 'all', label: 'All', count: (b: IdeaBoard) => Object.values(b.counts).reduce((a, n) => a + n, 0) },
  { key: 'saved', label: 'Saved', count: null }, // everything saved, whether it fits or not
] as const
type View = (typeof VIEWS)[number]['key']

const SORTS = [
  { key: '', label: 'Best fit first' },
  { key: 'pe', label: 'Lowest P/E' },
  { key: 'fall', label: 'Furthest below its high' },
  { key: 'growth', label: 'Fastest earnings growth' },
]

/** "/ideas": good businesses that are cheap and under pressure, ranked by stated rules. Everything here is measured. */
export function IdeasPage() {
  const [params, setParams] = useSearchParams()
  const view = VIEWS.find((v) => v.key === params.get('show'))?.key ?? 'ideas'
  const query: IdeaQuery = {
    fit: view === 'all' || view === 'saved' ? undefined : view, saved: view === 'saved', perp: params.has('perp'), region: params.get('region') ?? '',
    sector: params.get('sector') ?? '', q: params.get('q') ?? '', sort: params.get('sort') ?? '', limit: PAGE,
  }
  const key = JSON.stringify(query)
  const [board, setBoard] = useState<{ key: string; data: IdeaBoard } | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [attempt, setAttempt] = useState(0)
  const [more, setMore] = useState({ busy: false, error: '' })
  const [filters, setFilters] = useState(false) // phones: the filters are folded away
  const current = useRef(key)
  current.current = key

  useEffect(() => {
    const ctrl = new AbortController()
    setError(null)
    setMore({ busy: false, error: '' })
    valueApi.ideas(query, ctrl.signal).then(
      (data) => setBoard({ key, data }),
      (err) => {
        if (!ctrl.signal.aborted) setError(errorMessage(err, "Couldn't load the ideas."))
      },
    )
    return () => ctrl.abort()
  }, [key, attempt]) // `key` is the query

  const set = (name: string, value: string) =>
    setParams((prev) => {
      const next = new URLSearchParams(prev)
      if (value) next.set(name, value)
      else next.delete(name)
      return next
    }, { replace: true })

  const [text, setText] = useState(query.q ?? '')
  const typing = useRef(0)
  useEffect(() => () => clearTimeout(typing.current), [])
  const search = (value: string) => {
    setText(value)
    clearTimeout(typing.current)
    typing.current = window.setTimeout(() => set('q', value.trim()), 300)
  }
  const clear = () => {
    clearTimeout(typing.current)
    setText('')
    setParams(view === 'ideas' ? {} : { show: view }, { replace: true })
  }

  async function loadMore() {
    if (!board) return
    const asked = key
    setMore({ busy: true, error: '' })
    try {
      const next = await valueApi.ideas({ ...query, offset: board.data.ideas.length })
      if (current.current !== asked) return
      setBoard((b) => b && { key: asked, data: { ...next, ideas: [...b.data.ideas, ...next.ideas.filter((n) => !b.data.ideas.some((i) => i.symbol === n.symbol))] } })
      setMore({ busy: false, error: '' })
    } catch (err) {
      if (current.current === asked) setMore({ busy: false, error: errorMessage(err, "Couldn't load more.") })
    }
  }

  const { busy, toggle } = useSave((symbol, saved) =>
    setBoard((b) => b && { ...b, data: { ...b.data, ideas: b.data.ideas.map((i) => (i.symbol === symbol ? { ...i, saved: saved !== null } : i)) } }))

  const data = board?.data
  const fresh = board?.key === key
  const filtered = Boolean(query.perp || query.region || query.sector || query.q)
  return (
    <div className="mx-auto max-w-6xl px-4 py-8 md:px-8 md:py-10">
      <PageHeader
        title="Conviction ideas"
        subtitle="Good businesses that are cheap and under pressure, each with the case against it. Measured from reported accounts and prices; not advice."
      />
      <IdeasTabs />

      <div role="group" aria-label="Show" className="flex flex-wrap gap-2">
        {VIEWS.map((v) => (
          <Chip key={v.key} on={view === v.key} onClick={() => set('show', v.key === 'ideas' ? '' : v.key)}>
            {v.label}
            {data && v.count && view !== 'saved' && <span className="font-mono text-[12px] text-muted">{v.count(data)}</span>}
          </Chip>
        ))}
        <button type="button" aria-expanded={filters} aria-controls="idea-filters" onClick={() => setFilters(!filters)}
          className="inline-flex min-h-11 items-center px-2 text-[13.5px] font-medium text-accent-ink sm:hidden">
          {filters ? 'Hide filters' : 'Filters'}
        </button>
      </div>
      <div id="idea-filters" className={cx('mt-3 grid-cols-2 gap-2 sm:grid sm:grid-cols-3 lg:grid-cols-[1.4fr_1fr_1.2fr_1.2fr_auto]', filters ? 'grid' : 'hidden')}>
        <Input type="search" aria-label="Search by name or symbol" placeholder="Name or symbol" className="col-span-2 min-h-11 sm:col-span-1"
          value={text} maxLength={60} onChange={(e) => search(e.target.value)} />
        <Select aria-label="Region" className="min-h-11" value={query.region} onChange={(e) => set('region', e.target.value)}>
          <option value="">Every region</option>
          <option value="us">United States</option>
          <option value="asia">Asia</option>
        </Select>
        <Select aria-label="Sector" className="min-h-11" value={query.sector} onChange={(e) => set('sector', e.target.value)}>
          <option value="">Every sector</option>
          {(data?.sectors ?? (query.sector ? [query.sector] : [])).map((s) => <option key={s}>{s}</option>)}
        </Select>
        <Select aria-label="Order" className="min-h-11" value={query.sort} onChange={(e) => set('sort', e.target.value)}>
          {SORTS.map((s) => <option key={s.key} value={s.key}>{s.label}</option>)}
        </Select>
        <Chip on={Boolean(query.perp)} onClick={() => set('perp', query.perp ? '' : '1')}>Trades as a perpetual</Chip>
      </div>

      <div className="mt-5" aria-live="polite" aria-busy={!fresh && !error}>
        {error ? (
          <EmptyState title="The ideas didn't load." description={error} action={<Button variant="secondary" onClick={() => setAttempt((n) => n + 1)}>Try again</Button>} />
        ) : !data ? (
          <ul className="space-y-3">{[0, 1, 2].map((i) => <li key={i}><Skeleton className="h-44 w-full rounded-[14px]" /></li>)}</ul>
        ) : data.ideas.length === 0 ? (
          <Nothing board={data} view={view} filtered={filtered} onAll={() => set('show', 'no')} onClear={clear} />
        ) : (
          <div className={cx('transition-opacity', !fresh && 'opacity-60')}>
            <ul className="space-y-3">
              {data.ideas.map((i) => <li key={i.symbol}><IdeaCard idea={i} busy={busy === i.symbol} onSave={() => toggle(i.symbol, i.saved)} /></li>)}
            </ul>
            <LoadMore older={{ more: data.ideas.length < data.total, busy: more.busy, error: more.error, load: loadMore }} note={`${data.ideas.length} of ${data.total}`} />
          </div>
        )}
      </div>

      {data && (
        <div className="mt-10 grid items-start gap-5 lg:grid-cols-2">
          <Record record={data.record} />
          <section className="card p-5" aria-labelledby="how">
            <h2 id="how" className="font-display text-[19px] font-medium text-text">How the list is made</h2>
            <div className="mt-2 space-y-2.5 text-[13.5px] leading-relaxed text-muted">
              <p>{data.rankedBy}</p>
              <p>{data.tested}</p>
              <p>
                {data.read} of {data.covered} companies have been read{data.asOf ? `, the latest on ${fmtDay(data.asOf)}` : ''}. Accounts and
                prices are from Yahoo Finance{data.sec ? ', and US filings from the SEC' : ''}. {data.running ? 'They are read again after each US close.' : 'The daily read is switched off on this server.'}
              </p>
            </div>
          </section>
        </div>
      )}
    </div>
  )
}

const Chip = ({ on, onClick, children }: { on: boolean; onClick: () => void; children: ReactNode }) => (
  <button type="button" aria-pressed={on} onClick={onClick}
    className={cx('inline-flex min-h-11 items-center justify-center gap-1.5 rounded-lg border px-3.5 text-[13.5px] font-medium whitespace-nowrap transition-colors',
      on ? 'border-accent bg-accent-soft text-text' : 'border-border bg-surface text-muted hover:text-text')}>
    {children}
  </button>
)

function Nothing({ board, view, filtered, onAll, onClear }: { board: IdeaBoard; view: View; filtered: boolean; onAll: () => void; onClear: () => void }) {
  if (board.read === 0)
    return <EmptyState icon={<IconSignal size={20} />} title="No company has been read yet."
      description={board.running ? 'The first read is under way. The largest companies come first, so look again in a few minutes.' : 'The daily read is switched off on this server.'} />
  if (filtered) return <EmptyState title="Nothing matches these filters." action={<Button variant="secondary" className="min-h-11" onClick={onClear}>Clear the filters</Button>} />
  if (view === 'ideas')
    return <EmptyState title="Nothing fits today." description="No company is good, cheap and under pressure at once. That is an answer too: most days few are."
      action={<Button variant="secondary" className="min-h-11" onClick={onAll}>See what falls short, and why</Button>} />
  if (view === 'saved') return <EmptyState title="Nothing saved yet." description="The + on an idea keeps it here, with the price of that day." />
  return <EmptyState title="None." />
}

function IdeaCard({ idea: i, busy, onSave }: { idea: Idea; busy: boolean; onSave: () => void }) {
  return (
    <article className="card relative p-4 transition-colors hover:border-muted/50 sm:p-5" aria-label={i.name}>
      <div className="flex items-start gap-3">
        <AssetIcon symbol={i.symbol} name={i.name} size={34} />
        <div className="min-w-0 flex-1">
          <h2 className="mr-2.5 inline text-[16px] leading-snug font-semibold text-text">
            <Link to={`/ideas/${encodeURIComponent(i.symbol)}`} className="after:absolute after:inset-0 after:rounded-[14px] focus-visible:outline-none focus-visible:after:outline-2 focus-visible:after:outline-accent">{i.name}</Link>
          </h2>
          <FitBadge fit={i.fit} />
          <p className="mt-0.5 text-[12.5px] text-muted">{[i.symbol, i.sector, i.perp && `perp on ${i.venue}`].filter(Boolean).join(' · ')}</p>
        </div>
        <Sparkline values={i.spark} width={110} height={34} className="mt-1 hidden shrink-0 sm:block" />
        <button type="button" aria-pressed={i.saved} disabled={busy} onClick={onSave} aria-label={i.saved ? `Remove ${i.name} from saved` : `Save ${i.name}`}
          className={cx('relative z-10 -mt-1.5 -mr-1.5 grid size-11 shrink-0 place-items-center rounded-lg hover:bg-surface-2', i.saved ? 'text-accent-ink' : 'text-muted')}>
          {i.saved ? <IconCheck size={18} /> : <IconPlus size={18} />}
        </button>
      </div>
      {i.fit === 'not_enough' ? (
        <p className="mt-3 text-[13.5px] leading-relaxed text-muted">{i.reason}</p>
      ) : (
        <div className="mt-3.5 grid gap-x-8 gap-y-3.5 md:grid-cols-[minmax(0,1fr)_minmax(0,1.15fr)]">
          <dl className="grid grid-cols-3 gap-3">
            {QUESTIONS.map((q) => <PartAnswer key={q.key} label={q.short} part={i[q.key]} />)}
          </dl>
          <dl className="grid grid-cols-3 gap-3 text-[13.5px]">
            <Fact label="P/E" sub={i.peMedian != null ? `usual ${fmtTimes(i.peMedian)}` : undefined}>{fmtTimes(i.pe)}</Fact>
            <Fact label="From its high" sub={fmtLocal(i.price, i.currency)}>{fmtPct(i.from52wPct, { decimals: 0 })}</Fact>
            <Fact label="Earnings, year">{i.epsGrowthPct != null && i.epsGrowthPct <= -100 ? 'To a loss' : fmtPct(i.epsGrowthPct, { sign: true, decimals: 0 })}</Fact>
          </dl>
          {i.warnings.length > 0 && (
            <p className="flex min-w-0 gap-1.5 text-[13px] leading-snug text-text md:col-span-2">
              <IconAlert size={15} className="mt-px shrink-0 text-down" /> <span className="sr-only">Warnings: </span>{i.warnings.join(' · ')}
            </p>
          )}
        </div>
      )}
    </article>
  )
}

const Fact = ({ label, sub, children }: { label: string; sub?: string; children: ReactNode }) => (
  <div className="min-w-0">
    <dt className="text-[12px] text-muted">{label}</dt>
    <dd className="mt-0.5 font-medium text-text tabular-nums">{children}</dd>
    {sub && <dd className="text-[12px] text-muted tabular-nums">{sub}</dd>}
  </div>
)

const signed = (n: number | null) => fmtPct(n, { sign: true, decimals: 1 })

/** What the stocks that fitted did next: the page's own record, since it cannot be backtested. */
function Record({ record: r }: { record: IdeaRecord }) {
  return (
    <section className="card p-5" aria-labelledby="record">
      <h2 id="record" className="font-display text-[19px] font-medium text-text">What past ideas did next</h2>
      {r.count > 0 && (
        <dl className="mt-3 grid grid-cols-3 gap-3 text-[13.5px]">
          <Fact label="Now higher">{r.up} of {r.count}</Fact>
          <Fact label="Typical result" sub={r.medianIndexPct != null ? `S&P 500 ${signed(r.medianIndexPct)}` : undefined}>{signed(r.medianChangePct)}</Fact>
          <Fact label="Typical worst fall">{signed(r.medianLowPct)}</Fact>
        </dl>
      )}
      <p className="mt-3 text-[13.5px] leading-relaxed text-muted">{r.note}{r.count > 0 && ' Typical is the median.'}</p>
      {r.picks.length > 0 && (
        <Fold title={`Every one since ${fmtDay(r.since)}`}>
          <table className="w-full text-[13px] tabular-nums">
            <thead className="text-left text-[12px] text-muted">
              <tr><th className="pb-1 font-normal">First fitted</th><th className="pb-1 text-right font-normal">Since</th><th className="pb-1 text-right font-normal">Worst</th><th className="pb-1 text-right font-normal">S&P 500</th></tr>
            </thead>
            <tbody className="divide-y divide-border">
              {r.picks.map((p) => (
                <tr key={`${p.symbol} ${p.pickedOn}`}>
                  <td className="py-2 pr-2"><Link to={`/ideas/${encodeURIComponent(p.symbol)}`} className="font-medium text-text hover:underline">{p.name}</Link><span className="block text-[12px] text-muted">{fmtDay(p.pickedOn)}</span></td>
                  <td className="py-2 text-right">{p.lastOn > p.pickedOn ? signed(p.changePct) : 'New'}</td>
                  <td className="py-2 text-right">{p.lastOn > p.pickedOn ? signed(p.lowPct) : '—'}</td>
                  <td className="py-2 text-right">{signed(p.indexPct)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </Fold>
      )}
    </section>
  )
}
