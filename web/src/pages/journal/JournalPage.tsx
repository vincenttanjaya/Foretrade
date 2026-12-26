import { useEffect, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { PageHeader } from '../../components/layout/AppShell'
import { useToast } from '../../components/toast'
import { Button, buttonClass } from '../../components/ui/Button'
import { Card, CardHeader } from '../../components/ui/Card'
import { EmptyState } from '../../components/ui/EmptyState'
import { Skeleton } from '../../components/ui/Spinner'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtUsd } from '../../lib/format'
import { journal, useRead, type Account, type JournalFilter, type JournalTrade, type Stats } from '../../lib/journal'
import { usePortfolio } from '../../lib/portfolio'
import { usePoll } from '../../lib/usePoll'
import { Calendar } from './Calendar'
import { EarlyNote, Figures, Filters, localDay, useFilter } from './figures'
import { AccountBadge, Failed, TOUCH, TradeRow } from './parts'
import { Patterns } from './Patterns'
import { AccountNotes, NoReal, realCaveats } from './Real'
import { Reviews } from './Reviews'
import { SettingsButton } from './Settings'

const TABS = [['trades', 'Trades'], ['patterns', 'Patterns'], ['reviews', 'Reviews']] as const
type Tab = (typeof TABS)[number][0]

/** /journal: every round trip with the user's own notes, what the numbers can say about habits, and a weekly review. */
export function JournalPage() {
  const [query, setQuery] = useSearchParams()
  const tab: Tab = TABS.find(([id]) => id === query.get('tab'))?.[0] ?? 'trades'
  const account: Account = query.get('account') === 'real' ? 'real' : 'paper'
  const { portfolio } = usePortfolio()
  const revision = portfolio?.revision ?? 0
  const stats = useRead(`${account}:${revision}`, (signal) => journal.stats({ account }, signal), 'The journal could not be loaded.')
  const all = stats.value?.account === account ? stats.value : null
  // Best and worst prices come from candles read in the background: look again until they are in.
  usePoll(stats.reload, 20_000, !!(all?.measuring || all?.accounts.some((a) => a.reading && !a.limited)) && !stats.error)

  const go = (next: Record<string, string | null>) =>
    setQuery((q) => {
      for (const [k, v] of Object.entries(next)) v == null ? q.delete(k) : q.set(k, v)
      return q
    }, { replace: true })

  return (
    <div className="mx-auto max-w-6xl px-4 pt-5 pb-8 md:px-8 md:py-10">
      <PageHeader
        label={<span className="inline-flex items-center gap-2">Trading journal <AccountBadge account={account} /></span>}
        title="Journal"
        subtitle="Every trade from start to finish, what you were thinking, and what your own numbers can and can't tell you yet."
        actions={<SettingsButton />}
      />
      <div role="group" aria-label="Account" className="mb-4 flex gap-2">
        {(['paper', 'real'] as const).map((a) => (
          <button key={a} type="button" aria-pressed={a === account} onClick={() => go({ account: a === 'real' ? 'real' : null })} className={cx('flex-1 rounded-lg border px-4 text-sm sm:flex-none', TOUCH, a === account ? 'border-ink bg-surface font-medium text-text' : 'border-border text-muted hover:text-text')}>
            {a === 'paper' ? 'Paper account' : 'Real accounts'}
          </button>
        ))}
      </div>
      {account === 'real' && all && all.accounts.length > 0 && <AccountNotes accounts={all.accounts} />}
      <nav aria-label="Journal" className="mb-6 flex border-b border-border">
        {TABS.map(([id, label]) => (
          <button key={id} type="button" aria-current={id === tab ? 'page' : undefined} onClick={() => go({ tab: id === 'trades' ? null : id })} className={cx('-mb-px min-h-11 flex-1 border-b-2 px-4 text-sm font-medium transition-colors sm:flex-none sm:px-6', id === tab ? 'border-accent text-text' : 'border-transparent text-muted hover:text-text')}>
            {label}
          </button>
        ))}
      </nav>
      {stats.error && !all ? (
        <Failed onRetry={stats.reload}>{stats.error}</Failed>
      ) : !all ? (
        <Loading />
      ) : tab === 'reviews' ? (
        <Reviews key={account} account={account} />
      ) : all.trades + all.open + all.cutByReset + all.partial + all.skipped === 0 ? (
        account === 'real' ? <NoReal accounts={all.accounts} /> : <Nothing />
      ) : tab === 'patterns' ? (
        <Patterns key={account} account={account} all={all} revision={revision} />
      ) : (
        <Trades key={account} account={account} all={all} revision={revision} />
      )}
    </div>
  )
}

const Loading = () => (
  <div className="space-y-6" role="status" aria-label="Loading the journal">
    <Skeleton className="h-36 w-full" />
    <Skeleton className="h-72 w-full" />
  </div>
)

function Nothing() {
  return (
    <EmptyState
      title="No trades yet"
      description="Your first paper trade shows up here by itself, from the first buy to the last sell. Then you add what you were thinking."
      action={<Link to="/trade/BTC" className={buttonClass('primary', 'md', 'min-h-11')}>Open the trade page</Link>}
    />
  )
}

function Trades({ account, all, revision }: { account: Account; all: Stats; revision: number }) {
  const f = useFilter(account)
  const [day, setDay] = useState('')
  const key = JSON.stringify(f.filter) + revision
  const filtered = useRead(key + all.measuring, (signal) => (f.active ? journal.stats(f.filter, signal) : Promise.resolve(all)), 'The figures could not be loaded.')
  const s = f.active ? filtered.value : all
  return (
    <>
      <Filters all={all} f={f} />
      <Card className="p-5">
        {!s ? (
          filtered.error ? <Failed onRetry={filtered.reload}>{filtered.error}</Failed> : <Skeleton className="h-36 w-full" />
        ) : (
          <div aria-busy={filtered.stale}>
            <EarlyNote n={s.trades} />
            <Figures s={s} />
            <Caveats s={s} />
          </div>
        )}
      </Card>
      <div className="mt-6 grid items-start gap-6 lg:grid-cols-[minmax(0,5fr)_minmax(0,6fr)]">
        <Card className="p-4 sm:p-5">
          {s && <Calendar key={s.daily.at(-1)?.date ?? ''} days={s.daily} today={localDay(Date.now())} picked={day} onPick={setDay} />}
          <p className="mt-3 text-[12px] leading-relaxed text-muted">A trade's whole result counts on the day it closed, in your time zone ({all.zone}).</p>
        </Card>
        <List filter={day ? { ...f.filter, from: day, to: day, status: 'closed' } : f.filter} version={revision + all.measuring} day={day} onAllDays={() => setDay('')} />
      </div>
    </>
  )
}

function Caveats({ s }: { s: Stats }) {
  const lines = [
    s.best && s.pnlWithoutBest != null && s.trades > 2 && s.pnl > 0 && s.pnlWithoutBest <= 0 ? `One trade makes the whole profit: without ${s.best.symbol} (${fmtUsd(s.best.pnl, { sign: true })}) the result is ${fmtUsd(s.pnlWithoutBest, { sign: true })}.` : '',
    s.open ? `${s.open} open ${s.open === 1 ? 'trade is' : 'trades are'} not counted yet.` : '',
    s.cutByReset ? `${s.cutByReset} ${s.cutByReset === 1 ? 'trade was' : 'trades were'} still open when you reset the account, so ${s.cutByReset === 1 ? 'it has' : 'they have'} no result and ${s.cutByReset === 1 ? "isn't" : "aren't"} counted.` : '',
    s.skipped ? `${s.skipped} ${s.skipped === 1 ? 'fill closes' : 'fills close'} something bought before this history starts, and ${s.skipped === 1 ? 'is' : 'are'} left out.` : '',
    ...realCaveats(s),
  ].filter(Boolean)
  return lines.length ? <ul className="mt-5 space-y-1 border-t border-border pt-4 text-[12.5px] leading-relaxed text-muted">{lines.map((l) => <li key={l}>{l}</li>)}</ul> : null
}

function List({ filter, version, day, onAllDays }: { filter: JournalFilter; version: number; day: string; onAllDays: () => void }) {
  const key = JSON.stringify(filter)
  const first = useRead(`${key}:${version}`, (signal) => journal.trades(filter, signal), 'Your trades could not be loaded.')
  const [more, setMore] = useState<{ key: string; rows: JournalTrade[]; next: string | null }>({ key: '', rows: [], next: null })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const latest = useRef(first.key)
  useEffect(() => void (latest.current = first.key), [first.key])
  const page = first.value
  const older = more.key === first.key ? more : null
  const seen = new Set(page?.trades.map((t) => t.id))
  const rows = page ? [...page.trades, ...(older?.rows.filter((t) => !seen.has(t.id)) ?? [])] : []
  const next = older ? older.next : page?.nextCursor

  const load = async () => {
    if (!next || busy) return
    const at = first.key
    setBusy(true)
    setError('')
    try {
      const p = await journal.trades({ ...filter, before: next })
      if (latest.current === at) setMore({ key: at, rows: [...(older?.rows ?? []), ...p.trades], next: p.nextCursor })
    } catch (err) {
      setError(errorMessage(err, 'The older trades could not be loaded.'))
    } finally {
      setBusy(false)
    }
  }
  const title = day ? new Date(`${day}T00:00:00Z`).toLocaleDateString('en-US', { weekday: 'long', month: 'long', day: 'numeric', timeZone: 'UTC' }) : 'Your trades'
  return (
    <Card className="min-w-0 overflow-hidden">
      <CardHeader
        title={title}
        label={page ? `${page.total} ${page.total === 1 ? 'trade' : 'trades'}` : 'Trades'}
        actions={day ? <Button variant="secondary" size="sm" className={TOUCH} onClick={onAllDays}>All days</Button> : <ExportCsv filter={filter} disabled={!rows.length} />}
      />
      {first.error && !page ? (
        <div className="px-5"><Failed onRetry={first.reload}>{first.error}</Failed></div>
      ) : !page ? (
        <div className="space-y-3 p-5"><Skeleton className="h-12 w-full" /><Skeleton className="h-12 w-full" /></div>
      ) : rows.length === 0 ? (
        <p className="px-5 pb-6 text-sm text-muted">No trade matches these filters.</p>
      ) : (
        <ul className={cx('divide-y divide-border border-t border-border', first.stale && 'opacity-60')}>{rows.map((t) => <TradeRow key={t.id} trade={t} />)}</ul>
      )}
      {next && (
        <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border px-5 py-3">
          <p role={error ? 'alert' : 'status'} className={cx('text-[12.5px]', error ? 'text-down' : 'text-muted')}>{error || `${rows.length} of ${page?.total}`}</p>
          <Button variant="secondary" size="sm" loading={busy} className={TOUCH} onClick={load}>{error ? 'Try again' : 'Load more'}</Button>
        </div>
      )}
    </Card>
  )
}

function ExportCsv({ filter, disabled }: { filter: JournalFilter; disabled: boolean }) {
  const { toast } = useToast()
  const [busy, setBusy] = useState(false)
  const download = async () => {
    setBusy(true)
    try {
      const url = URL.createObjectURL(await journal.csv(filter))
      const a = document.createElement('a')
      a.href = url
      a.download = `foretrade-journal-${filter.account ?? 'paper'}-${localDay(Date.now())}.csv`
      a.click()
      setTimeout(() => URL.revokeObjectURL(url), 60_000)
    } catch (err) {
      toast(errorMessage(err, 'The export was interrupted. Please try again.'), 'error')
    } finally {
      setBusy(false)
    }
  }
  return <Button variant="secondary" size="sm" className={TOUCH} disabled={disabled} loading={busy} onClick={download}>Export CSV</Button>
}
