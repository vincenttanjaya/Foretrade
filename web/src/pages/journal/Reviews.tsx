import { useEffect, useState } from 'react'
import { useToast } from '../../components/toast'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { Card, CardHeader } from '../../components/ui/Card'
import { Disclaimer } from '../../components/ui/Disclaimer'
import { IconChevron } from '../../components/ui/icons'
import { Skeleton, Spinner } from '../../components/ui/Spinner'
import { useAuth } from '../../lib/auth'
import { errorMessage } from '../../lib/errors'
import { fmtUsd, timeAgo } from '../../lib/format'
import { journal, useRead, type Account, type JournalTrade, type Point, type Review, type Summary } from '../../lib/journal'
import { usePoll } from '../../lib/usePoll'
import { EarlyNote, Figures } from './figures'
import { Cited, Failed, TOUCH, TradeRow } from './parts'
import { PatternList } from './Patterns'

export const REVIEW_COST = 2 // credits (contract "AI credits")

const shift = (monday: string, weeks: number) => new Date(Date.parse(`${monday}T00:00:00Z`) + weeks * 7 * 86_400_000).toISOString().slice(0, 10)
const dayName = (d: string) => new Date(`${d}T00:00:00Z`).toLocaleDateString('en-US', { month: 'short', day: 'numeric', timeZone: 'UTC' })
/** "Dec 14 to Dec 20" for the week that starts on a Monday. */
export const weekName = (monday: string) => `${dayName(monday)} to ${dayName(new Date(Date.parse(`${monday}T00:00:00Z`) + 6 * 86_400_000).toISOString().slice(0, 10))}`

/** A week at a time: the measured summary, free, and a written review on request. */
export function Reviews({ account }: { account: Account }) {
  const { toast } = useToast()
  const { setCredits } = useAuth()
  const [start, setStart] = useState<string>() // undefined: this week, as the API sees it
  const week = useRead(`${account}:${start ?? ''}`, (signal) => journal.week(account, start, signal), 'The week could not be loaded.')
  const past = useRead(account, (signal) => journal.reviews(account, undefined, signal), 'Your reviews could not be loaded.')
  const [asking, setAsking] = useState(false)
  const [error, setError] = useState('')
  const w = week.value
  const latest = w?.reviews[0]
  const running = latest?.status === 'running'
  usePoll(week.reload, 3_000, running && !week.error)
  const settled = latest && !running ? latest.id + latest.status : ''
  useEffect(() => { if (settled) past.reload() }, [settled])
  useEffect(() => setError(''), [start])

  if (!w) return week.error ? <Failed onRetry={week.reload}>{week.error}</Failed> : <Skeleton className="h-96 w-full" />

  const ask = async () => {
    setAsking(true)
    setError('')
    try {
      const { credits } = await journal.startReview(account, w.start)
      setCredits(credits)
      week.reload()
    } catch (err) {
      setError(errorMessage(err, 'The review could not be started.'))
    } finally {
      setAsking(false)
    }
  }
  const remove = async (id: string) => {
    try {
      await journal.deleteReview(id)
      week.reload()
      past.reload()
    } catch (err) {
      toast(errorMessage(err, 'The review could not be deleted.'), 'error')
    }
  }
  const known = new Map(w.trades.map((t) => [t.id, t]))
  const current = start ?? w.start
  const clear = w.patterns.filter((p) => p.verdict === 'clear')
  const others = past.value?.reviews.filter((r) => r.weekStart !== w.start) ?? []
  return (
    <>
      <div className="mb-5 flex items-center justify-between gap-2 sm:justify-start">
        <Button variant="secondary" className="size-11 px-0" aria-label="Week before" onClick={() => setStart(shift(current, -1))}><IconChevron size={18} className="rotate-180" /></Button>
        <h2 aria-live="polite" className="min-w-0 px-2 text-center font-display text-[21px] leading-tight font-medium">{weekName(w.start)}<span className="block font-sans text-[12.5px] font-normal text-muted">{w.over ? 'Finished week' : 'This week so far'}</span></h2>
        <Button variant="secondary" className="size-11 px-0" aria-label="Week after" disabled={!w.over} onClick={() => setStart(shift(current, 1))}><IconChevron size={18} /></Button>
      </div>

      {w.trades.length === 0 ? (
        <Card className="p-5 text-sm text-muted">No trade closed in this week. A quiet week is not a bad week.</Card>
      ) : (
        <>
          <Card className="p-5">
            <EarlyNote n={w.summary.trades} />
            <Figures s={w.summary} />
            <p className="mt-5 border-t border-border pt-4 text-[13px] leading-relaxed text-muted">{compare(w.previous)}{w.unrated > 0 && ` ${w.unrated} of this week's trades ${w.unrated === 1 ? 'has' : 'have'} no mark for the decision yet: open ${w.unrated === 1 ? 'it' : 'them'} below to add one.`}</p>
          </Card>

          <Card className="mt-6">
            <CardHeader label="Written for you" title="What a coach would say" />
            <div className="px-5 pb-5">
              {latest && <Written review={latest} known={known} onDelete={remove} />}
              {!running && (
                <div className={latest ? 'mt-5 border-t border-border pt-4' : ''}>
                  <p className="mb-3 max-w-2xl text-[13.5px] leading-relaxed text-muted">The AI reads this week's measured numbers and your notes, nothing else. A figure that isn't in your data is thrown out.</p>
                  <Button loading={asking} className="min-h-11" variant={latest?.status === 'completed' ? 'secondary' : 'primary'} onClick={ask}>{latest?.status === 'completed' ? 'Write it again' : 'Write my review'} · {REVIEW_COST} credits</Button>
                  {error && <p role="alert" className="mt-3 text-[13px] text-down">{error}</p>}
                </div>
              )}
            </div>
          </Card>

          {clear.length > 0 && (
            <section className="mt-8">
              <h3 className="mb-3 font-display text-2xl font-medium">Habits that show clearly</h3>
              <PatternList patterns={clear} known={known} />
              <p className="mt-2 text-[12.5px] text-muted">Measured on all your trades up to the end of this week.</p>
            </section>
          )}

          <Card className="mt-6 overflow-hidden">
            <CardHeader label={`${w.trades.length} ${w.trades.length === 1 ? 'trade' : 'trades'}`} title="Closed this week" />
            <ul className="divide-y divide-border border-t border-border">{w.trades.map((t) => <TradeRow key={t.id} trade={t} />)}</ul>
          </Card>
        </>
      )}

      {others.length > 0 && (
        <Card className="mt-6 overflow-hidden">
          <CardHeader title="Earlier reviews" />
          <ul className="divide-y divide-border border-t border-border">
            {others.map((r) => (
              <li key={r.id}>
                <button type="button" onClick={() => setStart(r.weekStart)} className="flex min-h-14 w-full items-center gap-3 px-5 py-3 text-left hover:bg-surface-2">
                  <span className="min-w-0 flex-1">
                    <span className="block text-sm font-medium text-text">{weekName(r.weekStart)}</span>
                    <span className="block truncate text-[12.5px] text-muted">{r.status === 'completed' ? r.review?.headline || `${r.trades} trades` : r.status === 'running' ? 'Being written' : 'Not finished'}</span>
                  </span>
                  <IconChevron size={16} className="shrink-0 text-muted" />
                </button>
              </li>
            ))}
          </ul>
          {past.value?.nextCursor && <p className="border-t border-border px-5 py-3 text-[12.5px] text-muted">The newest 50 are listed. Older ones are on their own week.</p>}
        </Card>
      )}
    </>
  )
}

function compare(before: Summary) {
  if (!before.trades) return 'No trade closed the week before.'
  return `The week before: ${fmtUsd(before.pnl, { sign: true })} from ${before.trades} ${before.trades === 1 ? 'trade' : 'trades'}, ${before.wins} won.`
}

const KIND = { good: ['Good', 'up'], bad: ['Costly', 'down'], watch: ['Watch', 'outline'] } as const

function Written({ review: r, known, onDelete }: { review: Review; known: Map<string, JournalTrade>; onDelete: (id: string) => void }) {
  if (r.status === 'running')
    return <p role="status" className="flex items-center gap-3 py-2 text-sm text-muted"><Spinner className="size-5" /> Reading your week. This takes about a minute, and you can leave the page.</p>
  if (r.status === 'failed' || !r.review) return <p className="text-sm leading-relaxed text-down">{r.error || 'This review was not finished.'}</p>
  const { headline, points, keep, change } = r.review
  return (
    <article aria-label="Written review">
      {headline && <p className="font-display text-xl leading-snug text-text">{headline}</p>}
      <ul className="mt-4 space-y-4">
        {points.map((p, i) => (
          <li key={i}>
            <Badge tone={KIND[p.kind ?? 'watch'][1]}>{KIND[p.kind ?? 'watch'][0]}</Badge>
            <p className="mt-1.5 text-[14.5px] leading-relaxed text-text">{p.text}</p>
            <Cited ids={p.trades} known={known} />
          </li>
        ))}
      </ul>
      <div className="mt-5 grid gap-3 md:grid-cols-2">
        <Takeaway title="Keep doing this" point={keep} known={known} />
        <Takeaway title="Change this next week" point={change} known={known} />
      </div>
      <div className="mt-4 flex flex-wrap items-center justify-between gap-2">
        <p className="text-[12.5px] text-muted">Written {timeAgo(r.completedAt ?? r.createdAt)} from {r.trades} {r.trades === 1 ? 'trade' : 'trades'} · {r.account === 'paper' ? <Disclaimer className="inline-flex" /> : 'not financial advice'}</p>
        <Button variant="ghost" size="sm" className={TOUCH} onClick={() => onDelete(r.id)}>Delete</Button>
      </div>
    </article>
  )
}

function Takeaway({ title, point, known }: { title: string; point: Point; known: Map<string, JournalTrade> }) {
  return (
    <div className="rounded-xl border border-border bg-surface-2/60 p-4">
      <h4 className="label">{title}</h4>
      <p className="mt-1.5 text-[14.5px] leading-relaxed text-text">{point.text}</p>
      <Cited ids={point.trades} known={known} />
    </div>
  )
}
