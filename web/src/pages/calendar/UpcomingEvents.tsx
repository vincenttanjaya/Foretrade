import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { IconAlert } from '../../components/ui/icons'
import { Skeleton } from '../../components/ui/Spinner'
import { addDays, calendarApi, daysBetween, eventDay, eventTime, localDay, relativeDay, shownDay, windowText, type Calendar, type CalendarEvent, type Liquidation } from '../../lib/calendar'
import { cx } from '../../lib/cx'

/** The reader's next `days` of events: earnings of `symbols` (of what they hold or watch without it) and the big releases. */
export function useUpcoming(symbols: string[] | undefined, days: number) {
  const [state, setState] = useState<{ key: string; calendar: Calendar | null } | null>(null)
  const today = localDay()
  const key = `${symbols ? symbols.join(',') : '*'}|${today}|${days}`
  useEffect(() => {
    const ctrl = new AbortController()
    calendarApi.read({ from: addDays(today, -1), to: addDays(today, days + 1), symbols, mine: !symbols }, ctrl.signal).then(
      (calendar) => setState({ key, calendar }),
      () => {
        if (!ctrl.signal.aborted) setState({ key, calendar: null })
      },
    )
    return () => ctrl.abort()
  }, [key]) // `key` is the request
  if (state?.key !== key) return { loading: true, failed: false, events: [], unknown: [], calendar: null }
  const calendar = state.calendar
  const now = Date.now()
  const events = (calendar?.events ?? []).filter((e) => {
    if (e.kind !== 'earnings' && !e.major) return false
    if (!shownDay(e, today, addDays(today, days))) return false
    if (e.when === 'exact') return Date.parse(e.at) > now - 3_600_000 // an hour old is over
    return e.when !== 'before' || e.certainty === 'estimated' || Date.parse(e.at) > now
  })
  return { loading: false, failed: !calendar, events, unknown: (calendar?.reports ?? []).filter((r) => r.state === 'unknown'), calendar }
}

/** "Tomorrow, after 4:00 AM"; an estimate's window. */
function whenText(e: CalendarEvent, inline = false): string {
  if (e.certainty === 'estimated') return inline ? `${windowText(e)} (estimate)` : `${windowText(e)}, estimate`
  const day = relativeDay(eventDay(e))
  return (inline ? day.toLowerCase() : day) + (eventTime(e) && `, ${eventTime(e)}`)
}

/** "Coming up": a short list for other pages. Mount it with the symbols that matter there, or without for what the reader holds and watches. */
const liquidationAway = (l: Liquidation) =>
  l.held && l.pct <= 0 ? 'your position is past its liquidation price' : `${l.held ? 'your liquidation is' : `at ${l.leverage}× liquidation is`} ${l.pct.toFixed(1)}% away`

export function UpcomingEvents({ symbols, days = 7, limit = 5, className }: { symbols?: string[]; days?: number; limit?: number; className?: string }) {
  const { loading, failed, events, unknown } = useUpcoming(symbols, days)
  return (
    <section aria-label="Coming up" className={className}>
      <div className="mb-1 flex items-center justify-between gap-3">
        <h2 className="font-display text-[19px] leading-snug font-medium text-text">Coming up</h2>
        <Link to="/calendar" className="inline-flex min-h-11 items-center text-[13px] font-medium text-accent-ink hover:underline">Calendar →</Link>
      </div>
      {loading ? (
        <div role="status" aria-label="Loading what is coming up" className="space-y-2"><Skeleton className="h-10 w-full" /><Skeleton className="h-10 w-full" /></div>
      ) : failed ? (
        <p className="text-[13.5px] text-muted">The calendar didn’t load. Open it to try again.</p>
      ) : (
        <>
          {events.length === 0 && <p className="text-[13.5px] text-muted">No known report or big release in the next {days} days.</p>}
          <ul className="divide-y divide-border">
            {events.slice(0, limit).map((e) => (
              <li key={e.id} className="flex items-baseline justify-between gap-3 py-2">
                <span className="min-w-0 text-[13.5px] text-text">{e.title}</span>
                <span className="shrink-0 text-right text-[12.5px] text-muted">{whenText(e)}</span>
              </li>
            ))}
          </ul>
          {events.length > limit && <p className="pt-1 text-[12.5px] text-muted">and {events.length - limit} more</p>}
          {unknown.length > 0 && (
            <p className="mt-2 flex items-start gap-1.5 text-[12.5px] leading-snug text-accent-ink">
              <IconAlert size={14} className="mt-0.5 shrink-0" />
              <span>Report date not known: {unknown.slice(0, 6).map((r) => r.symbol).join(', ')}{unknown.length > 6 && ` and ${unknown.length - 6} more`}.</span>
            </p>
          )}
        </>
      )}
    </section>
  )
}

/** One line for a symbol's own page: its report, or a release that moves everything, within a week. Nothing while there is nothing to say. */
export function EventNotice({ symbol, className }: { symbol: string; className?: string }) {
  const { events, unknown, calendar } = useUpcoming([symbol], 7)
  const next: CalendarEvent | undefined = events.find((e) => e.kind === 'earnings') ?? events[0]
  const line = 'flex min-h-11 w-full items-center gap-2 rounded-lg px-3 py-2 text-[13px] leading-snug'
  if (!next) {
    if (unknown.length === 0 || !calendar?.holding.includes(unknown[0].symbol)) return null
    return <Link to="/calendar" className={cx(line, 'bg-surface-2 text-muted hover:text-text', className)}><IconAlert size={15} className="shrink-0" /><span>You hold {symbol}, and its next report date isn’t known. Look it up.</span></Link>
  }
  const close = next.kind === 'earnings' && daysBetween(localDay(), next.certainty === 'estimated' ? next.from : eventDay(next)) <= 1
  const m = next.moves
  return (
    <Link to="/calendar" className={cx(line, close ? 'bg-down/10 text-down' : 'bg-accent-soft text-accent-ink', className)}>
      <IconAlert size={15} className="shrink-0" />
      <span className="min-w-0">
        <span className="font-medium">{next.title}</span> {whenText(next, true)}.
        {m && next.kind === 'earnings' && ` Usual move ${m.medianPct.toFixed(1)}%${next.liquidation ? `; ${liquidationAway(next.liquidation)}` : ''}.`}
      </span>
    </Link>
  )
}
