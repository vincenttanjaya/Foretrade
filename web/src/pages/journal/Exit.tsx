// "Was it the stock or the leverage?": what the price did after a trade ended, on the trade's own page and over all of them.
import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { Badge } from '../../components/ui/Badge'
import { Card, CardHeader } from '../../components/ui/Card'
import { Skeleton } from '../../components/ui/Spinner'
import { cx } from '../../lib/cx'
import { fmtDate, fmtPct, fmtPrice, fmtQty, fmtUsd } from '../../lib/format'
import { groupKey, journal, useRead, VERDICTS, type ExitDay, type ExitReview, type ExitSummary, type JournalFilter, type JournalTrade, type Rung, type Verdict } from '../../lib/journal'
import { usePoll } from '../../lib/usePoll'
import { Cited, Failed, RangeBar, TOUCH } from './parts'

const HEAD = 'px-5 pt-4 pb-1 text-[13px] font-medium text-text'

/** One closed trade: the verdict, the price 1, 5 and 20 days on, and the position kept at other leverage. */
export function ExitCard({ trade: t }: { trade: JournalTrade }) {
  const read = useRead(t.id, (signal) => journal.exit(t.id, signal), 'The prices after this trade could not be loaded.')
  const x = read.value?.exit
  return (
    <Card className="mt-6 overflow-hidden">
      <CardHeader title={x && !x.city ? 'Was it the price or the leverage?' : 'Was it the stock or the leverage?'} />
      {!x ? (
        <div className="px-5 pb-5">{read.error ? <Failed onRetry={read.reload}>{read.error}</Failed> : <Skeleton className="h-40 w-full" />}</div>
      ) : (
        <>
          <Said verdict={x.verdict} />
          {x.status === 'pending' && <div className="px-5 pb-3"><Failed onRetry={read.reload}>Nothing is lost. Try again in a minute.</Failed></div>}
          {x.days.length > 0 && <Days x={x} />}
          {x.asOf && <Kept x={x} trade={t} />}
          {x.notes.length > 0 && (
            <details className="border-t border-border px-5 text-[12.5px] leading-relaxed text-muted">
              <summary className="flex min-h-11 cursor-pointer items-center text-[13px] font-medium text-accent-ink">What this rests on</summary>
              <ul className="space-y-1.5 pb-5">{x.notes.map((n) => <li key={n}>{n}</li>)}</ul>
            </details>
          )}
        </>
      )}
    </Card>
  )
}

function Said({ verdict: v }: { verdict: Verdict }) {
  return (
    <div className="px-5 pb-4">
      <p className="flex flex-wrap items-center gap-2 text-[16px] font-medium text-text">
        {v.title}
        {v.estimate && <Badge tone="outline">Estimate</Badge>}
      </p>
      <p className="mt-1 max-w-3xl text-[13.5px] leading-relaxed text-muted">{v.text}</p>
    </div>
  )
}

const Row = ({ left, sub, right, rightSub }: { left: ReactNode; sub?: ReactNode; right: ReactNode; rightSub?: ReactNode }) => (
  <li className="flex items-start justify-between gap-4 px-5 py-3 text-[13.5px]">
    <span className="min-w-0"><span className="block text-text">{left}</span>{sub && <span className="block text-[12.5px] leading-snug text-muted">{sub}</span>}</span>
    <span className="shrink-0 text-right"><span className="block font-mono text-[13px] text-text tabular-nums">{right}</span>{rightSub && <span className="block text-[12.5px] leading-snug text-muted">{rightSub}</span>}</span>
  </li>
)

function Days({ x }: { x: ExitReview }) {
  return (
    <section aria-label="The price after your exit" className="border-t border-border">
      <h4 className={HEAD}>The price after your exit{x.exit > 0 && <span className="font-normal text-muted"> at {fmtPrice(x.exit)}</span>}</h4>
      <ul className="divide-y divide-border">
        {x.days.map((d) => (
          <Row
            key={d.day}
            left={`${d.day} ${x.unit}${d.day === 1 ? '' : 's'} later`}
            sub={<>{d.at ? fmtDate(d.at) : 'Date not known'}{gone(d, x.own)}</>}
            right={d.status === 'later' ? 'Not yet' : d.status === 'unknown' ? 'Unknown' : <>{fmtPrice(d.price)} <span className="text-muted">({fmtPct(d.movePct, { sign: true })})</span></>}
            rightSub={d.usd != null && more(d.usd, d.held === 'yes')}
          />
        ))}
      </ul>
      <p className="px-5 pb-4 text-[12.5px] leading-relaxed text-muted">The percentage is the move in your trade's direction: plus means it went on without you. The dollars are for the whole position, before funding.</p>
    </section>
  )
}

/** What the move came to; for a position that would not have been there, or may not, it is only what it would have been. */
const more = (usd: number, held: boolean) => (Math.abs(usd) < 0.005 ? 'no difference' : `${fmtUsd(Math.abs(usd))} ${usd > 0 ? 'more' : 'less'} ${held ? 'for you' : 'had it lasted'}`)
function gone(d: ExitDay, own: Rung) {
  if (d.status !== 'measured' || d.held === 'yes') return null
  if (d.held === 'unknown') return ' · not known if your position would have lasted'
  return own.real ? ' · already liquidated' : ` · at ${fmtQty(own.leverage)}x it would have been liquidated before`
}

/** The position kept until the 20th day, or so far: at its own leverage, and at less for a trade that lost. */
function Kept({ x, trade }: { x: ExitReview; trade: JournalTrade }) {
  const when = x.over ? `on ${fmtDate(x.asOf)}` : 'so far'
  const name = x.own.leverage ? `At ${fmtQty(x.own.leverage)}x, as you had it` : trade.leverage == null && trade.account === 'real' ? 'At your own leverage' : 'Without leverage, as you had it'
  return (
    <section aria-label="If you had kept the position" className="border-t border-border">
      <h4 className={cx(HEAD, 'flex flex-wrap items-center gap-2')}>
        {x.over ? 'If you had kept it for the 20 days' : 'If you had kept it until now'} <Badge tone="outline">Estimate</Badge>
      </h4>
      <ul className="divide-y divide-border">
        {x.rungs.map((r) => <Kind key={r.leverage} r={r} name={`At ${fmtQty(r.leverage)}x`} when={when} />)}
        <Kind r={x.own} name={name} when={when} />
      </ul>
      <p className="px-5 pb-4 text-[12.5px] leading-relaxed text-muted">
        The dollars are the whole trade's result after costs. Less leverage doesn't make a wrong idea right. It takes more money, and buys time.
      </p>
    </section>
  )
}

function Kind({ r, name, when }: { r: Rung; name: string; when: string }) {
  const [says, right]: [ReactNode, ReactNode] = {
    survived: [`Would have survived${r.margin ? `, with ${fmtUsd(r.margin, { decimals: 0 })} behind it` : ''}`, fmtUsd(r.pnl, { sign: true })] as [ReactNode, ReactNode],
    liquidated: [<span className="text-down">{r.real ? 'Liquidated' : 'Would have been liquidated'} on {fmtDate(r.at)}</span>, fmtUsd(r.pnl, { sign: true })] as [ReactNode, ReactNode],
    unclear: ['Too close to tell from these prices', 'Unknown'] as [ReactNode, ReactNode],
    backed: ['Your account carried it further than its own margin would have. How far it could have gone is not known', 'Unknown'] as [ReactNode, ReactNode],
    unknown: ['Not known', 'Unknown'] as [ReactNode, ReactNode],
  }[r.status]
  return <Row left={name} sub={says} right={right} rightSub={r.status === 'survived' ? when : undefined} />
}

/** The verdicts over all the trades a filter picks, held back until there are enough. */
export function ExitPanel({ filter, revision, known }: { filter: JournalFilter; revision: number; known: Map<string, JournalTrade> }) {
  const read = useRead(JSON.stringify(filter) + revision, (signal) => journal.exits(filter, signal), 'The verdicts on your exits could not be loaded.')
  const s = read.value
  usePoll(read.reload, 20_000, !!s?.pending && !read.error)
  return (
    <Card className="mt-8 overflow-hidden" aria-busy={read.stale}>
      <CardHeader title="Was it the stock or the leverage?" />
      <p className="max-w-3xl px-5 pb-4 text-[13.5px] leading-relaxed text-muted">Every closed trade, looked at again 20 trading days after it ended: where the price was then, and whether your position would have lived to see it.</p>
      {!s ? <div className="px-5 pb-5">{read.error ? <Failed onRetry={read.reload}>{read.error}</Failed> : <Skeleton className="h-32 w-full" />}</div> : <Summed s={s} known={known} />}
    </Card>
  )
}

const n = (count: number, one = 'trade', many = `${one}s`) => `${count} ${count === 1 ? one : many}`

function Summed({ s, known }: { s: ExitSummary; known: Map<string, JournalTrade> }) {
  const left = [
    s.pending ? `${n(s.pending)} still being read. This page updates by itself.` : '',
    s.soon ? `${n(s.soon)} ended less than 20 trading days ago, so it is too soon to say.` : '',
    s.unknown ? `${n(s.unknown)} without a verdict: prices, leverage or fills are missing. Open one to see why.` : '',
    s.older ? `${n(s.older, 'older trade')} not looked at.` : '',
  ].filter(Boolean)
  return (
    <>
      {s.early ? (
        <p className="mx-5 mb-5 rounded-lg border border-border bg-accent-soft/60 px-3.5 py-2.5 text-[13px] leading-relaxed text-text">
          <strong className="font-medium">Too early to tell.</strong> Needs {s.need} trades with a verdict. So far there {s.judged === 1 ? 'is' : 'are'} {s.judged}.
        </p>
      ) : (
        <ul aria-label="Verdicts" className="divide-y divide-border border-t border-border">
          {s.verdicts.map((v) => (
            <li key={v.id} className="grid gap-x-6 gap-y-2 px-5 py-3.5 md:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] md:items-center">
              <div className="flex items-baseline justify-between gap-3 md:block">
                <div className="text-sm font-medium text-text">{VERDICTS[v.id]}</div>
                <div className="shrink-0 text-[12.5px] text-muted">{n(v.trades)}</div>
              </div>
              <div>
                <div className="mb-1 text-[12.5px] text-muted">{fmtPct(v.share.value, { decimals: 0 })}, likely {fmtPct(v.share.low, { decimals: 0 })} to {fmtPct(v.share.high, { decimals: 0 })}</div>
                <RangeBar range={v.share} min={0} max={100} />
              </div>
              <div className="md:col-span-2"><Cited ids={v.ids.slice(0, 3)} known={known} /></div>
            </li>
          ))}
        </ul>
      )}
      {!s.early && (
        <section aria-label="By leverage" className="border-t border-border">
          <h4 className={HEAD}>By the leverage you used</h4>
          <ul className="divide-y divide-border">
            {s.leverage.map((r) => (
              <li key={r.key} className="px-5 py-3 text-[13.5px]">
                <span className="font-medium text-text">{groupKey('leverage', r.key)}</span> <span className="text-muted">· {n(r.trades)}</span>
                <span className="mt-0.5 block text-[12.5px] leading-relaxed text-muted">
                  {r.verdicts ? s.verdicts.flatMap((v) => (r.verdicts![v.id] ? [`${VERDICTS[v.id]}: ${r.verdicts![v.id]}`] : [])).join(' · ') : `Too few to judge. It takes ${s.need}.`}
                </span>
              </li>
            ))}
          </ul>
        </section>
      )}
      {s.early && s.recent.length > 0 && (
        <section aria-label="The last ones" className="border-t border-border">
          <h4 className={HEAD}>One trade at a time</h4>
          <ul className="divide-y divide-border">
            {s.recent.map((r) => (
              <li key={r.id}>
                <Link to={`/journal/trades/${encodeURIComponent(r.id)}`} className={cx('flex flex-wrap items-center justify-between gap-x-4 px-5 py-2.5 text-[13.5px] hover:bg-surface-2', TOUCH)}>
                  <span className="text-text">{r.symbol} {r.side}{r.leverage ? ` ${fmtQty(r.leverage)}x` : ''}, closed {fmtDate(r.closedAt)}</span>
                  <span className="text-muted">{r.verdict.title}{r.verdict.estimate && ' (estimate)'}</span>
                </Link>
              </li>
            ))}
          </ul>
        </section>
      )}
      <div className="space-y-1 border-t border-border px-5 py-4 text-[12.5px] leading-relaxed text-muted">
        {left.map((l) => <p key={l}>{l}</p>)}
        <p>It judges how an exit turned out, not whether it was a good decision when you made it.</p>
      </div>
    </>
  )
}
