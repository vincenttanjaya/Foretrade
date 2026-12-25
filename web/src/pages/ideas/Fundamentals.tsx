import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { Card, CardHeader } from '../../components/ui/Card'
import { IconAlert, IconArrowRight } from '../../components/ui/icons'
import { Skeleton } from '../../components/ui/Spinner'
import { ApiError } from '../../lib/api'
import { cx } from '../../lib/cx'
import { fmtDay, valueApi, type IdeaStock, type MeasureGroup, type ValueMeasure } from '../../lib/value'
import { FitBadge, PartAnswer, partSum, QUESTIONS } from './parts'

const GROUPS: { key: MeasureGroup; label: string }[] = [
  { key: 'valuation', label: 'What it costs' },
  { key: 'growth', label: 'Growth' },
  { key: 'quality', label: 'Quality' },
  { key: 'balance', label: 'Debt and shares' },
  { key: 'price', label: 'Price' },
]

/** "Price over diluted earnings per share · to 30 Sep 2026 · public by about 29 Nov 2026 · Yahoo Finance" */
const about = (m: ValueMeasure) =>
  [
    m.note.replace(/\.$/, ''),
    m.to && !/^From .+ to /.test(m.note) && `${m.group === 'price' ? 'on' : 'to'} ${fmtDay(m.to)}`, // a growth's note is its period already
    m.filed && `public ${m.filedEstimated ? 'by about' : 'on'} ${fmtDay(m.filed)}`,
    m.source,
  ].filter(Boolean).join(' · ')

/** Every measure with the period it covers, when it became public and where it is from. */
export function Measures({ measures }: { measures: ValueMeasure[] }) {
  return (
    <div className="grid gap-x-10 gap-y-6 md:grid-cols-2">
      {GROUPS.map((g) => {
        const rows = measures.filter((m) => m.group === g.key)
        return rows.length > 0 && (
          <section key={g.key} aria-label={g.label}>
            <h3 className="label">{g.label}</h3>
            <dl className="mt-1 divide-y divide-border">
              {rows.map((m) => (
                <div key={m.key} className="py-2.5">
                  <div className="flex items-baseline justify-between gap-4">
                    <dt className="text-[13.5px] text-text">{m.label}</dt>
                    <dd className="shrink-0 text-[14px] font-semibold text-text tabular-nums">{m.text}</dd>
                  </div>
                  <p className="mt-0.5 text-[12.5px] leading-relaxed text-muted">
                    {about(m)}
                    {m.url && <> · <a className="underline underline-offset-2 hover:text-text" href={m.url} target="_blank" rel="noopener noreferrer">filing</a></>}
                  </p>
                </div>
              ))}
            </dl>
          </section>
        )
      })}
    </div>
  )
}

const KEY = ['pe', 'peMedian', 'epsGrowth', 'margin', 'fcfYield', 'netDebtEbitda']

/**
 * A stock's accounts in one small card, for the trade page: `<Fundamentals symbol={symbol} />`. It loads itself and
 * shows nothing for a coin, a fund or an index (the API answers 404); any other failure is one quiet line.
 */
export function Fundamentals({ symbol, className }: { symbol: string; className?: string }) {
  const [got, setGot] = useState<{ symbol: string; stock?: IdeaStock; none?: boolean } | null>(null)
  useEffect(() => {
    const ctrl = new AbortController()
    valueApi.stock(symbol, ctrl.signal).then(
      (stock) => setGot({ symbol, stock }),
      (err) => {
        if (!ctrl.signal.aborted) setGot({ symbol, none: err instanceof ApiError && err.status === 404 })
      },
    )
    return () => ctrl.abort()
  }, [symbol])

  if (got?.symbol !== symbol) return <Skeleton className={cx('h-40 w-full rounded-[14px]', className)} />
  const s = got.stock
  if (got.none) return null
  if (!s) return <p className={cx('text-[13px] text-muted', className)}>The company's accounts couldn't be loaded.</p>
  const raised = s.trap.filter((t) => t.state === 'raised')
  return (
    <Card className={className} role="region" aria-label={`${s.name} fundamentals`}>
      <CardHeader label="Fundamentals" title={s.name} actions={<FitBadge fit={s.fit} />} />
      <div className="space-y-4 px-5 pb-5">
        {s.fit === 'not_enough' ? (
          <p className="text-[13.5px] leading-relaxed text-muted">{s.reason || 'There is not enough data to judge it.'}</p>
        ) : (
          <>
            <dl className="grid grid-cols-3 gap-3">
              {QUESTIONS.map((q) => <PartAnswer key={q.key} label={q.short} part={partSum(s[q.key])} />)}
            </dl>
            <dl className="grid grid-cols-2 gap-x-6 gap-y-2 border-t border-border pt-3 text-[13px]">
              {KEY.map((k) => s.measures.find((m) => m.key === k)).filter((m) => m != null).map((m) => (
                <div key={m.key} className="flex items-baseline justify-between gap-2">
                  <dt className="text-muted">{m.label}</dt>
                  <dd className="shrink-0 font-medium text-text tabular-nums">{m.text}</dd>
                </div>
              ))}
            </dl>
            {raised.length > 0 && (
              <p className="flex gap-1.5 text-[13px] leading-snug text-text">
                <IconAlert size={15} className="mt-px shrink-0 text-down" />
                {raised.map((t) => t.label).join(' · ')}
              </p>
            )}
          </>
        )}
        <div className="flex flex-wrap items-center justify-between gap-x-4">
          <p className="text-[12.5px] text-muted">{s.source}{s.priceDate && `, prices to ${fmtDay(s.priceDate)}`}</p>
          <Link to={`/ideas/${encodeURIComponent(s.symbol)}`} className="inline-flex min-h-11 items-center gap-1.5 text-[13.5px] font-medium text-accent-ink hover:underline">
            Every check <IconArrowRight size={15} />
          </Link>
        </div>
      </div>
    </Card>
  )
}
