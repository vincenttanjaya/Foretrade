import { useEffect, useState, type ReactNode } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router'
import { PageHeader } from '../../components/layout/AppShell'
import { Badge } from '../../components/ui/Badge'
import { Button, buttonClass } from '../../components/ui/Button'
import { Card } from '../../components/ui/Card'
import { EmptyState } from '../../components/ui/EmptyState'
import { IconAlert, IconRisk } from '../../components/ui/icons'
import { Skeleton } from '../../components/ui/Spinner'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtDate, fmtUsd, timeAgo } from '../../lib/format'
import { asked, readBooks, readRisk, writeRisk, type RiskBook, type RiskQuery } from '../../lib/risk'
import { RealBadge } from '../live/PositionCard'
import { PastDays } from './PastDays'
import { WhatIf } from './WhatIf'
import { bets, collateral, LEFT_OUT, liquidated, noAnswer, room, share, usd } from './words'

/** "/risk": the worst past days on everything one account holds, how many bets that is, and what a move or a trade would change. */
export function RiskPage() {
  const [params, setParams] = useSearchParams()
  const location = useLocation()
  const [q, setQ] = useState<RiskQuery>(() => readRisk(params))
  const [books, setBooks] = useState<RiskBook[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [attempt, setAttempt] = useState(0)
  const [asking] = useState(() => asked(q)) // came with a question: on a phone its answer stands first
  const key = writeRisk(q)

  // The form leads and the URL follows it. Only a link from elsewhere (no `own` state) sets the form.
  const own = (location.state as { own?: boolean } | null)?.own === true
  useEffect(() => {
    if (!own) setQ(readRisk(params))
  }, [location.key])
  useEffect(() => {
    const timer = setTimeout(() => setParams(key, { replace: true, state: { own: true } }), 350)
    return () => clearTimeout(timer)
  }, [key])

  useEffect(() => {
    const ctrl = new AbortController()
    readBooks(ctrl.signal).then(
      (r) => {
        setBooks(r.books)
        setError(null)
      },
      (err) => {
        if (!ctrl.signal.aborted) setError(errorMessage(err, 'Your positions could not be read. Please try again.'))
      },
    )
    return () => ctrl.abort()
  }, [attempt])

  const set = (patch: Partial<RiskQuery>) => setQ((old) => ({ ...old, ...patch }))
  // Without a choice, the first account with something open.
  const book = books && (books.find((b) => b.id === q.book) ?? books.find((b) => b.positions.length > 0) ?? books[0])
  const whatIf = book && (
    <div className="min-w-0 lg:col-start-2 lg:row-span-2 lg:row-start-1">
      <WhatIf key={book.id} book={book} q={q} set={set} />
    </div>
  )
  return (
    <div className="mx-auto max-w-6xl px-4 pt-6 pb-12 md:px-8 md:pt-10 max-md:[&>header]:mb-4">
      <PageHeader title="If it all falls at once" subtitle={<span className="hidden md:inline">The worst past days, played on everything you hold now.</span>} />
      {error && (
        <div role="alert" className="card mb-4 flex flex-wrap items-center gap-x-4 gap-y-2 px-5 py-4 text-sm text-down">
          <IconAlert size={18} className="shrink-0" />
          <span className="min-w-0 flex-1">{error}</span>
          <Button variant="secondary" className="h-11" onClick={() => (setError(null), setAttempt((n) => n + 1))}>
            Try again
          </Button>
        </div>
      )}
      {books && books.length > 1 && book && <Books books={books} book={book} onChange={(id) => set({ book: id })} />}
      {!book ? (
        !error && <Loading />
      ) : (
        <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_360px] lg:items-start">
          {asking && whatIf}
          <div className="min-w-0 lg:col-start-1">
            {book.positions.length === 0 ? (
              <EmptyState
                icon={<IconRisk size={20} />}
                title="Nothing is open"
                description={book.account === 'paper' ? 'Open a paper position, or try a trade under "What if" first.' : 'This account holds nothing just now.'}
                action={
                  book.account === 'paper' && (
                    <Link to="/trade/BTC" className={buttonClass('secondary')}>
                      Go to Trade
                    </Link>
                  )
                }
              />
            ) : (
              <Answer book={book} />
            )}
          </div>
          {!asking && whatIf}
          {book.positions.length > 0 && (
            <div className="min-w-0 space-y-4 lg:col-start-1">
              <Together book={book} />
              <OneCut book={book} />
              <LeftOut book={book} />
              <HowWorked book={book} />
            </div>
          )}
        </div>
      )}
    </div>
  )
}

const kind = (b: RiskBook) => (b.account === 'real' ? <RealBadge /> : <Badge tone="outline">Paper</Badge>)

/** One account at a time: paper and real money are never added up. */
function Books({ books, book, onChange }: { books: RiskBook[]; book: RiskBook; onChange: (id: string) => void }) {
  return (
    <div role="group" aria-label="Account" className="mb-4 flex flex-wrap gap-2">
      {books.map((b) => (
        <button
          key={b.id}
          type="button"
          aria-pressed={b.id === book.id}
          onClick={() => onChange(b.id)}
          className={cx(
            'flex h-11 max-w-full items-center gap-2 rounded-lg border px-3 text-[14px] font-medium transition-colors',
            b.id === book.id ? 'border-accent-ink bg-surface text-text' : 'border-border text-muted hover:bg-surface-2 hover:text-text',
          )}
        >
          {kind(b)}
          <span className="truncate">{b.label}</span>
        </button>
      ))}
    </div>
  )
}

/** The answer in two sentences, four figures, then the days it comes from. */
function Answer({ book: b }: { book: RiskBook }) {
  const real = b.account === 'real'
  const priced = b.positions.some((p) => p.value != null)
  return (
    <Card className="p-5">
      <div className="mb-3 flex flex-wrap items-center gap-x-2.5 gap-y-1 text-[13px] text-muted">
        {kind(b)}
        <span className="font-medium text-text">{b.label}</span>
        {real && (
          <span>
            read-only{b.syncedAt ? `, read ${timeAgo(b.syncedAt)}` : ''}
            {b.estimated ? ', equity and margin estimated' : ''}
          </span>
        )}
      </div>
      {b.problem && (
        <p className="mb-3 flex items-start gap-1.5 text-[13px] leading-snug text-down">
          <IconAlert size={14} className="mt-0.5 shrink-0" />
          {b.problem}
        </p>
      )}
      {b.answer.length > 0 ? (
        <>
          <p className="font-display text-[22px] leading-snug font-medium text-pretty text-text md:text-[26px]">{b.answer[0]}</p>
          {b.answer.slice(1).map((line) => (
            <p key={line} className="mt-1.5 text-[15px] leading-relaxed text-pretty text-text">
              {line}
            </p>
          ))}
        </>
      ) : (
        <p className="text-[15px] leading-relaxed text-text">{noAnswer(b)}</p>
      )}
      <dl className="mt-5 grid grid-cols-2 gap-x-4 gap-y-4 sm:grid-cols-3">
        {b.liquidates && (
          <>
            <Figure label="Move that liquidates it" value={room(b)} hint={!b.roomKnown ? 'The money behind it, or a price, is missing' : b.roomPct == null ? undefined : `every price against you at once${b.roomOf ? `; ${b.roomOf} first` : ''}`} />
            <Figure label="Past days liquidated" value={liquidated(b)} hint={b.past.days ? `since ${fmtDate(b.past.from)}` : undefined} />
            <Figure label="Collateral to outlast them all" value={collateral(b)} hint={b.past.need > 0 ? 'on top of what is there' : undefined} />
          </>
        )}
        <Figure label="Separate bets" value={bets(b)} hint={b.bets ? 'positions, counted by how they move' : priced ? 'too few days in common' : undefined} />
        <Figure
          label="Net"
          value={priced ? fmtUsd(b.net, { decimals: 0, sign: true }) : 'Unknown'}
          hint={priced ? `${usd(b.gross)} in all, ${b.net < 0 ? 'more short than long' : 'more long than short'}${b.positions.some((p) => p.value == null) ? '; without what has no price' : ''}` : undefined}
        />
        <Figure
          label="Like the S&P 500"
          value={b.market ? `${usd(Math.abs(b.market.usd))} ${b.market.usd < 0 ? 'short' : 'long'}` : 'Unknown'}
          hint={b.market ? (Math.abs(b.market.corr) < 0.3 ? 'but it mostly goes its own way' : 'moves with it like that much of it') : undefined}
        />
      </dl>
      {b.past.days > 0 && (
        <div className="mt-6 border-t border-border pt-5">
          <PastDays past={b.past} />
          <p className="mt-3 text-[13px] leading-relaxed text-muted">
            {b.past.days.toLocaleString('en-US')} past days, each played on all positions at once.
            {b.positions.some((p) => p.estimated && !p.leftOut) && ' An estimate: a stock perp is played with the stock’s own history.'} A day worse than these can come.
          </p>
        </div>
      )}
    </Card>
  )
}

function Figure({ label, value, hint }: { label: string; value: string; hint?: string }) {
  return (
    <div className="min-w-0">
      <dt className="text-[12.5px] leading-snug text-muted">{label}</dt>
      <dd className="mt-0.5 font-mono text-[16px] font-medium text-text tabular-nums">{value}</dd>
      {hint && <dd className="mt-0.5 text-[12px] leading-snug text-muted">{hint}</dd>}
    </div>
  )
}

/** Each position's share of the size beside its share of the risk, and what moves as one. */
function Together({ book: b }: { book: RiskBook }) {
  const rows = b.positions.filter((p) => p.riskPct != null).sort((x, y) => y.riskPct! - x.riskPct!)
  if (!b.bets || rows.length < 2) return null
  const most = Math.max(...rows.map((p) => Math.max(p.sharePct ?? 0, Math.abs(p.riskPct!))), 1)
  return (
    <Card className="p-5">
      <h2 className="font-display text-[19px] leading-snug font-medium text-text">Where the risk sits</h2>
      <ul className="mt-2 space-y-1 text-[14px] leading-relaxed text-text">
        {b.bets.clusters.map((c) => (
          <li key={c.symbols.join()}>
            {c.symbols.join(', ')} move together: {share(c.exposurePct)} of the size, {share(c.riskPct)} of the risk.
          </li>
        ))}
        {b.bets.hedges.map((h) => (
          <li key={`${h.a} ${h.b}`}>
            {h.a} and {h.b} mostly cancel each other out.
          </li>
        ))}
        {b.bets.clusters.length + b.bets.hedges.length === 0 && <li>No two of these moved closely together.</li>}
      </ul>
      <div className="mt-4 flex flex-wrap gap-x-5 gap-y-1 text-[12.5px] text-muted" aria-hidden="true">
        <span className="flex items-center gap-1.5">
          <span className="h-2 w-4 rounded-r-[4px] bg-muted/75" /> Share of the size
        </span>
        <span className="flex items-center gap-1.5">
          <span className="h-2 w-4 rounded-r-[4px] bg-accent-ink" /> Share of the risk
        </span>
      </div>
      <ul className="mt-2 divide-y divide-border">
        {rows.map((p) => (
          <li key={p.symbol + p.side} className="grid grid-cols-[92px_minmax(0,1fr)] items-center gap-x-3 py-2.5 sm:grid-cols-[120px_minmax(0,1fr)]">
            <span className="min-w-0">
              <span className="block truncate text-[14px] font-medium text-text">{p.symbol}</span>
              <span className="block truncate text-[12px] text-muted">
                {p.side} {fmtUsd(Math.abs(p.value ?? 0), { compact: true })}
              </span>
            </span>
            <span className="space-y-[2px]">
              <Bar pct={p.sharePct ?? 0} most={most} className="bg-muted/75" name="of the size" />
              <Bar pct={p.riskPct!} most={most} className="bg-accent-ink" name={p.riskPct! < 0 ? 'of the risk: it takes some away' : 'of the risk'} />
            </span>
          </li>
        ))}
      </ul>
      <p className="mt-2 text-[13px] leading-relaxed text-muted">
        Measured on the last {b.bets.days} weekdays. On an ordinary day all of it together moves by about {usd(b.bets.usualDay)}.
      </p>
    </Card>
  )
}

function Bar({ pct, most, className, name }: { pct: number; most: number; className: string; name: string }) {
  return (
    <span className="flex items-center gap-2" title={`${share(pct)} ${name}`}>
      <span className="flex h-2 min-w-0 flex-1">
        <span className={cx('h-full rounded-r-[4px]', className)} style={{ width: `${Math.max((Math.max(pct, 0) / most) * 100, 0.5)}%` }} />
      </span>
      <span className="w-12 text-right font-mono text-[12px] text-text tabular-nums">
        {share(pct)}
        <span className="sr-only"> {name}</span>
      </span>
    </span>
  )
}

/** The half-close that takes most off the worst day per dollar closed. */
function OneCut({ book: b }: { book: RiskBook }) {
  const now = b.past.worstDays[0]
  if (!now || b.cuts.length < 2) return null
  return (
    <Card className="p-5">
      <h2 className="font-display text-[19px] leading-snug font-medium text-text">What one smaller position would change</h2>
      {b.cut ? (
        <p className="mt-2 text-[15px] leading-relaxed text-pretty text-text">
          With half of {b.cut.symbol} closed ({usd(b.cut.close)}), the worst past day would have cost {usd(-b.cut.worst)} instead of {usd(-now.pnl)}: {cents(b.cut.perDollar)} less for each dollar closed. No other half does more per dollar.
        </p>
      ) : (
        <p className="mt-2 text-[15px] leading-relaxed text-text">Closing half of any one position would not have made the worst past day smaller.</p>
      )}
      <p className="mt-1.5 text-[13px] leading-relaxed text-muted">Arithmetic on past days, not advice. It does not say which position is good to hold.</p>
      <details className="mt-1 text-[13px]">
        <summary className="flex min-h-11 cursor-pointer items-center font-medium text-accent-ink">Half of each position</summary>
        <table className="w-full">
          <thead>
            <tr className="border-b border-border text-left text-[12px] text-muted">
              <th scope="col" className="py-1.5 font-medium">
                Half of
              </th>
              <th scope="col" className="py-1.5 pl-3 text-right font-medium">
                Closed
              </th>
              <th scope="col" className="py-1.5 pl-3 text-right font-medium">
                Worst day then
              </th>
              <th scope="col" className="py-1.5 pl-3 text-right font-medium">
                Less per $
              </th>
            </tr>
          </thead>
          <tbody className="divide-y divide-border">
            {b.cuts.map((c, i) => (
              <tr key={`${c.symbol} ${i}`}>
                <th scope="row" className="py-2 text-left font-normal text-text">
                  {c.symbol}
                </th>
                <td className="py-2 pl-3 text-right font-mono text-[12.5px] tabular-nums">{usd(c.close)}</td>
                <td className="py-2 pl-3 text-right font-mono text-[12.5px] tabular-nums">{usd(c.worst)}</td>
                <td className="py-2 pl-3 text-right font-mono text-[12.5px] tabular-nums">{c.saves > 0 ? cents(c.perDollar) : c.saves < 0 ? 'costs more' : 'nothing'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </details>
    </Card>
  )
}

const cents = (x: number) => (x < 0.01 ? 'under 1¢' : `${Math.round(x * 100)}¢`)

function LeftOut({ book: b }: { book: RiskBook }) {
  const out = b.positions.filter((p) => p.leftOut !== '')
  if (!out.length) return null
  return (
    <Card className="p-5">
      <h2 className="font-display text-[19px] leading-snug font-medium text-text">Not in the past days</h2>
      <p className="mt-2 text-[14px] leading-relaxed text-text">
        {b.leftOutPct > 0 ? `${share(b.leftOutPct)} of your exposure could not be played, so its risk is not in the figures above.` : 'These are not in the figures above.'}
        {out.some((p) => p.value == null) && ' How much of it has no price is not known.'}
      </p>
      <ul className="mt-2 divide-y divide-border text-[13.5px]">
        {out.map((p, i) => (
          <li key={`${p.symbol} ${i}`} className="flex flex-wrap items-baseline justify-between gap-x-4 py-2">
            <span className="font-medium text-text">{p.symbol}</span>
            <span className="text-muted">
              {p.value != null && `${usd(Math.abs(p.value))}, `}
              {LEFT_OUT[p.leftOut as Exclude<typeof p.leftOut, ''>](p)}
            </span>
          </li>
        ))}
      </ul>
    </Card>
  )
}

function HowWorked({ book: b }: { book: RiskBook }) {
  return (
    <details className="card px-5">
      <summary className="flex min-h-14 cursor-pointer items-center text-[15px] font-medium text-text">How this is worked out</summary>
      <ul className="list-disc space-y-2 pb-5 pl-4 text-[13.5px] leading-relaxed text-muted">
        {b.notes.map((n) => (
          <li key={n}>{n}</li>
        ))}
      </ul>
    </details>
  )
}

function Loading(): ReactNode {
  return (
    <Card className="p-5" aria-busy="true">
      <p role="status" className="sr-only">
        Playing the past days on your positions
      </p>
      <Skeleton className="h-5 w-40" />
      <Skeleton className="mt-4 h-7 w-full" />
      <Skeleton className="mt-2 h-7 w-2/3" />
      <Skeleton className="mt-6 h-64 w-full" />
    </Card>
  )
}
