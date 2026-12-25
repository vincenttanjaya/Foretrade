import { useEffect, useState } from 'react'
import { Link, useParams } from 'react-router'
import { AssetIcon } from '../../components/ui/AssetIcon'
import { Button, buttonClass } from '../../components/ui/Button'
import { EmptyState } from '../../components/ui/EmptyState'
import { IconArrowRight, IconCheck, IconPlus } from '../../components/ui/icons'
import { LineChart } from '../../components/ui/LineChart'
import { Skeleton } from '../../components/ui/Spinner'
import { ApiError } from '../../lib/api'
import { useAssetsIfAny } from '../../lib/assets'
import { errorMessage } from '../../lib/errors'
import { fmtCompact, fmtPct } from '../../lib/format'
import { fmtDay, fmtLocal, fmtTimes, valueApi, type DatedValue, type Fit, type IdeaStock, type ValueQuarter } from '../../lib/value'
import { Measures } from './Fundamentals'
import { Evidence, FitBadge, Fold, PartCard, QUESTIONS } from './parts'
import { useSave } from './useSave'
import { WhyDown } from './WhyDown'

const MEANING: Record<Fit, string> = {
  fits: 'All three answers are yes. Read the case against it before anything else.',
  fits_warnings: 'All three answers are yes, but the case against it has something to say first.',
  close: 'Two answers are yes and one is only partly.',
  no: 'At least one answer is no.',
  not_enough: 'It cannot be judged yet.',
}

/** "/ideas/:symbol": one company in full: the three questions, the case against, the note, and the numbers. */
export function IdeaPage() {
  const symbol = (useParams().symbol ?? '').toUpperCase()
  const [got, setGot] = useState<IdeaStock | null>(null)
  const [error, setError] = useState<{ symbol: string; missing: boolean; text: string } | null>(null)
  const [attempt, setAttempt] = useState(0)
  const assets = useAssetsIfAny()
  const { busy, toggle } = useSave((s, saved) => setGot((p) => (p?.symbol === s ? { ...p, saved } : p)))

  useEffect(() => {
    const ctrl = new AbortController()
    setError(null)
    valueApi.stock(symbol, ctrl.signal).then(setGot, (err) => {
      if (!ctrl.signal.aborted) setError({ symbol, missing: err instanceof ApiError && err.status === 404, text: errorMessage(err, "Couldn't load this company.") })
    })
    return () => ctrl.abort()
  }, [symbol, attempt])

  const s = got?.symbol === symbol ? got : null
  const back = <Link to="/ideas" className="inline-flex min-h-11 items-center text-[13.5px] text-muted hover:text-text">← Conviction ideas</Link>
  if (error?.symbol === symbol && !s)
    return (
      <div className="mx-auto max-w-6xl px-4 py-8 md:px-8">
        {back}
        <h1 className="sr-only">{symbol}</h1>
        <EmptyState className="mt-4" title={error.missing ? `No company accounts for ${symbol}.` : "The company didn't load."}
          description={error.missing ? 'Coins, funds and indices report no earnings, so there is nothing to judge here.' : error.text}
          action={!error.missing && <Button variant="secondary" className="min-h-11" onClick={() => setAttempt((n) => n + 1)}>Try again</Button>} />
      </div>
    )
  if (!s)
    return (
      <div className="mx-auto max-w-6xl space-y-5 px-4 py-8 md:px-8" aria-busy="true">
        {back}
        <h1 className="sr-only">{symbol}</h1>
        <Skeleton className="h-24 w-full rounded-[14px]" />
        <Skeleton className="h-72 w-full rounded-[14px]" />
      </div>
    )

  const tradable = Boolean(assets?.bySymbol[symbol])
  const judged = s.fit !== 'not_enough' || s.business.checks.length > 0
  const raised = s.trap.filter((t) => t.state === 'raised')
  const open = s.trap.filter((t) => t.state === 'unknown')
  const clear = s.trap.filter((t) => t.state === 'clear')
  return (
    <div className="mx-auto max-w-6xl px-4 py-6 md:px-8 md:py-8">
      {back}
      <header className="mt-1 flex flex-wrap items-start justify-between gap-x-6 gap-y-4">
        <div className="flex min-w-0 items-start gap-3.5">
          <AssetIcon symbol={s.symbol} name={s.name} size={44} />
          <div className="min-w-0">
            <h1 className="font-display text-[28px] leading-[1.1] font-medium tracking-[-0.015em] text-text md:text-[36px]">{s.name}</h1>
            <p className="mt-1.5 text-[13.5px] text-muted">{[s.symbol, s.sector, s.perp && `perp on ${s.venue}`].filter(Boolean).join(' · ')}</p>
          </div>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button variant="secondary" className="min-h-11" aria-pressed={s.saved !== null} disabled={busy !== null} onClick={() => toggle(s.symbol, s.saved !== null)}>
            {s.saved ? <IconCheck size={16} /> : <IconPlus size={16} />} {s.saved ? 'Saved' : 'Save'}
          </Button>
          {tradable && <Link to={`/trade/${encodeURIComponent(s.symbol)}`} className={buttonClass('secondary', 'md', 'min-h-11')}>Open chart <IconArrowRight size={16} /></Link>}
        </div>
      </header>

      <div className="mt-4 flex flex-wrap items-center gap-x-3 gap-y-2 text-[14px] leading-relaxed">
        <FitBadge fit={s.fit} />
        <p className="min-w-0 text-text">{MEANING[s.fit]} {s.fit === 'not_enough' && s.reason}</p>
      </div>
      <p className="mt-1.5 text-[13px] leading-relaxed text-muted">
        {s.priceDate ? `${fmtLocal(s.price, s.currency)} at the close of ${fmtDay(s.priceDate)}. ` : ''}
        {s.saved && `You saved it on ${fmtDay(s.saved.at)}${s.saved.price ? ` at ${fmtLocal(s.saved.price, s.saved.currency)}` : ''}. `}
        Accounts from <a href={s.sourceUrl} target="_blank" rel="noopener noreferrer" className="underline underline-offset-2 hover:text-text">{s.source}</a>
        {s.measuredAt && `, measured ${fmtDay(s.measuredAt)}`}.
      </p>

      {judged && (
        <>
          <div className="mt-6 grid items-start gap-4 lg:grid-cols-3">
            {QUESTIONS.map((q) => <PartCard key={q.key} question={q.full} part={s[q.key]} />)}
          </div>

          <section className="card mt-4 p-5" aria-labelledby="against">
            <h2 id="against" className="font-display text-[19px] font-medium text-text">Is it cheap for a good reason?</h2>
            {raised.length > 0 ? (
              <ul className="mt-1 grid gap-x-10 md:grid-cols-2">
                {raised.map((t) => <Evidence key={t.key} state="raised" label={t.label}>{t.text}</Evidence>)}
              </ul>
            ) : (
              <p className="mt-2 text-[14px] leading-relaxed text-text">
                None of the {clear.length} signs of a value trap that could be measured show up. That is not proof there is none.
              </p>
            )}
            {open.length > 0 && (
              <>
                <h3 className="label mt-4">Look these up yourself</h3>
                <ul className="grid gap-x-10 md:grid-cols-2">
                  {open.map((t) => <Evidence key={t.key} state="unknown" label={t.label}>{t.text}</Evidence>)}
                </ul>
              </>
            )}
            {clear.length > 0 && (
              <Fold title={`${clear.length} signs checked and clear`}>
                <ul className="grid gap-x-10 md:grid-cols-2">
                  {clear.map((t) => <Evidence key={t.key} state="clear" label={t.label}>{t.text}</Evidence>)}
                </ul>
              </Fold>
            )}
          </section>
        </>
      )}

      <div className="mt-4">
        <WhyDown stock={s} reviewable={tradable} onNote={(note) => setGot((p) => (p?.symbol === note.symbol ? { ...p, note } : p))} />
      </div>

      {s.leverage && <Holding leverage={s.leverage} />}

      {(s.peHistory || s.prices.length > 1) && (
        <div className="mt-4 grid gap-4 lg:grid-cols-2">
          {s.peHistory && (
            <section className="card min-w-0 p-5" aria-labelledby="pe-history">
              <h2 id="pe-history" className="font-display text-[19px] font-medium text-text">Its P/E over time</h2>
              <p className="mt-1 mb-3 text-[13px] leading-relaxed text-muted">
                Usually {fmtTimes(s.peHistory.median)}; between {fmtTimes(s.peHistory.low)} and {fmtTimes(s.peHistory.high)} since {fmtDay(s.peHistory.since)}.
                {s.peHistory.skipped > 0 && ` ${s.peHistory.skipped} weeks without a meaningful P/E are left out.`}
              </p>
              <LineChart height={220} format={(v) => fmtTimes(v)} series={[
                { name: 'P/E', points: points(s.peHistory.points) },
                { name: 'Its median', muted: true, points: points(s.peHistory.points.map((p) => ({ ...p, value: s.peHistory!.median }))) },
              ]} />
            </section>
          )}
          {s.prices.length > 1 && (
            <section className="card min-w-0 p-5" aria-labelledby="price-history">
              <h2 id="price-history" className="font-display text-[19px] font-medium text-text">Its price, three years</h2>
              <p className="mt-1 mb-3 text-[13px] leading-relaxed text-muted">Weekly closes in {s.currency}, adjusted for splits.{s.high52wOn && ` Its 52-week high was on ${fmtDay(s.high52wOn)}.`}</p>
              <LineChart height={220} format={(v) => v.toLocaleString('en-US', { maximumFractionDigits: v >= 1000 ? 0 : 2 })} series={[{ name: s.symbol, points: points(s.prices) }]} />
            </section>
          )}
        </div>
      )}

      {s.quarters.length > 0 && <Quarters quarters={s.quarters} currency={s.accountsCurrency} />}

      {s.measures.length > 0 && (
        <section className="card mt-4 p-5" aria-labelledby="measures">
          <h2 id="measures" className="font-display text-[19px] font-medium text-text">Every number, its date and its source</h2>
          <Fold title={`Show all ${s.measures.length}`}><div className="pt-2"><Measures measures={s.measures} /></div></Fold>
        </section>
      )}
      <p className="mt-5 max-w-3xl text-[13px] leading-relaxed text-muted">{s.tested} Nothing here is advice.</p>
    </div>
  )
}

const points = (v: DatedValue[]) => v.map((p) => ({ t: Date.parse(`${p.date}T00:00:00Z`) / 1000, v: p.value }))

/** Said once, with the stock's own numbers: being right about the business does not carry a leveraged position through a dip. */
function Holding({ leverage: l }: { leverage: NonNullable<IdeaStock['leverage']> }) {
  return (
    <section className="card mt-4 p-5" aria-labelledby="holding">
      <h2 id="holding" className="font-display text-[19px] font-medium text-text">Holding it with leverage</h2>
      <p className="mt-2 max-w-3xl text-[14px] leading-relaxed text-text">{l.text}</p>
      <div className="mt-3 max-w-2xl">
        <table className="w-full text-[13.5px] tabular-nums">
          <thead className="text-left text-[12px] text-muted">
            <tr>
              <th className="pr-3 pb-1.5 align-bottom font-normal">Fall</th>
              <th className="pr-3 pb-1.5 align-bottom font-normal">Takes the margin at</th>
              <th className="pr-3 pb-1.5 text-right font-normal">Within a week</th>
              <th className="pb-1.5 text-right font-normal">Within a month</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-border">
            {l.dips.map((d) => (
              <tr key={d.pct}>
                <td className="py-2 pr-3 font-medium text-text">{d.pct}%</td>
                <td className="py-2 pr-3 text-muted">{Math.round(100 / d.pct)}× and above</td>
                <td className="py-2 pr-3 text-right text-text">{share(d.weekPct)}</td>
                <td className="py-2 text-right text-text">{share(d.monthPct)}</td>
              </tr>
            ))}
          </tbody>
        </table>
        {l.worstDay && <p className="mt-2 text-[13px] text-muted">Its worst day was {fmtPct(l.worstDay.pct, { decimals: 1 })}, on {fmtDay(l.worstDay.date)}.</p>}
      </div>
      {/* ── MOUNT POINT: hold planner ──────────────────────────────────────────────────────────────────────────────
          "Can I survive holding this at N×?" (the `hold` agent's component) goes here, given the page's symbol, e.g.
          <HoldPlanner symbol={symbol} />. Pass `symbol` down from IdeaPage; when it mounts, the table above can go. */}
    </section>
  )
}

const share = (n: number) => (n > 0 && n < 1 ? '<1%' : fmtPct(n, { decimals: 0 }))

function Quarters({ quarters, currency }: { quarters: ValueQuarter[]; currency: string }) {
  const half = quarters.some((q) => q.half)
  return (
    <section className="card mt-4 p-5" aria-labelledby="reports">
      <h2 id="reports" className="font-display text-[19px] font-medium text-text">Its latest reports</h2>
      <p className="mt-1 text-[13px] text-muted">In {currency}. Growth is against the same {half ? 'period' : 'quarter'} a year before.</p>
      <table className="mt-3 w-full text-[13.5px] tabular-nums">
        <thead className="text-left text-[12px] text-muted">
          <tr>
            <th className="pb-1.5 font-normal">{half ? 'Period to' : 'Quarter to'}</th>
            <th className="pb-1.5 text-right font-normal">Revenue</th>
            <th className="pb-1.5 text-right font-normal">Margin</th>
            <th className="pb-1.5 text-right font-normal">EPS</th>
            <th className="hidden pb-1.5 text-right font-normal sm:table-cell">Public</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-border">
          {[...quarters].reverse().map((q) => (
            <tr key={q.to} className="align-top">
              <td className="py-2 pr-2 text-text">{fmtDay(q.to)}{(q.half || q.derived) && <span className="block text-[12px] text-muted">{q.half ? 'half year' : 'the year less nine months'}</span>}</td>
              <td className="py-2 text-right text-text">{fmtCompact(q.revenue)}{q.revenueGrowthPct != null && <span className="block text-[12px] text-muted">{fmtPct(q.revenueGrowthPct, { sign: true, decimals: 0 })}</span>}</td>
              <td className="py-2 text-right text-text">{fmtPct(q.operatingMarginPct, { decimals: 0 })}</td>
              <td className="py-2 text-right text-text">{perShare(q.eps)}{q.epsYearAgo != null && <span className="block text-[12px] text-muted">was {perShare(q.epsYearAgo)}</span>}</td>
              <td className="hidden py-2 text-right text-muted sm:table-cell">{q.filed ? `${q.filedEstimated ? 'by about ' : ''}${fmtDay(q.filed)}` : '—'}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  )
}

const perShare = (n: number | null) => (n == null ? '—' : n.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: Math.abs(n) >= 100 ? 0 : 2 }))
