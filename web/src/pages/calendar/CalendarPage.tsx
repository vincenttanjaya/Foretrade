import { useEffect, useId, useState } from 'react'
import { useSearchParams } from 'react-router'
import { PageHeader } from '../../components/layout/AppShell'
import { Button } from '../../components/ui/Button'
import { Card } from '../../components/ui/Card'
import { EmptyState } from '../../components/ui/EmptyState'
import { IconAlert, IconChevron } from '../../components/ui/icons'
import { Skeleton } from '../../components/ui/Spinner'
import { addDays, byDay, calendarApi, fmtEventDay, fmtShortDay, isPast, localDay, monday, relativeDay, SHOW, shows, type Calendar, type CalendarEvent, type EarningsReport } from '../../lib/calendar'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { DateDialog } from './DateDialog'
import { EventRow } from './EventRow'
import { ExchangeChanges } from './ExchangeChanges'
import { WeekGrid } from './WeekGrid'

const SPAN = 14 // days on screen: this week and the next

/** "/calendar": what is coming that can move a position, day by day in the reader's own time. */
export function CalendarPage() {
  const [params, setParams] = useSearchParams()
  const today = localDay()
  const show = SHOW.find((s) => s.key === params.get('show'))?.key ?? 'all'
  const asked = params.get('from') ?? ''
  const start = monday(/^20\d\d-\d\d-\d\d$/.test(asked) && !Number.isNaN(Date.parse(asked)) ? asked : today)
  const end = addDays(start, SPAN - 1)
  const [data, setData] = useState<{ start: string; calendar: Calendar } | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [editing, setEditing] = useState('')

  useEffect(() => {
    const ctrl = new AbortController()
    setError('')
    // A day more on both sides: an event's date is the one where it happens, its day here is the reader's.
    calendarApi.read({ from: addDays(start, -1), to: addDays(end, 1) }, ctrl.signal).then(
      (calendar) => setData({ start, calendar }),
      (err) => {
        if (!ctrl.signal.aborted) setError(errorMessage(err, "Couldn't load the calendar."))
      },
    )
    return () => ctrl.abort()
  }, [start, end, attempt])

  const set = (name: string, value: string) =>
    setParams((prev) => {
      const next = new URLSearchParams(prev)
      if (value) next.set(name, value)
      else next.delete(name)
      return next
    }, { replace: true })
  const go = (day: string) => set('from', day === monday(today) ? '' : day)

  const fresh = data?.start === start
  const calendar = data?.calendar
  const reports: Record<string, EarningsReport> = Object.fromEntries((calendar?.reports ?? []).map((r) => [r.symbol, r]))
  const whys: Record<string, string> = Object.fromEntries(Object.values(reports).filter((r) => r.event).map((r) => [r.event!.id, r.why])) // a past report of the same company has another id
  const days = fresh && calendar ? byDay(calendar.events.filter((e) => shows(e, show)), start, end) : []
  const ahead = days.filter((d) => d.day >= today || start !== monday(today)) // the agenda starts today
  const unknown = (calendar?.reports ?? []).filter((r) => r.state === 'unknown')
  const report = editing ? (reports[editing] ?? asReport(calendar?.events.find((e) => e.symbol === editing && !isPast(e)))) : undefined

  return (
    <div className="mx-auto max-w-6xl px-4 py-8 md:px-8 md:py-10">
      <PageHeader title="Calendar" subtitle="Earnings, central banks and market holidays ahead, and how far prices moved on such days before. Times are yours." />

      {calendar && <Unknown reports={unknown} holding={calendar.holding} onSet={setEditing} />}

      <div role="group" aria-label="Show" className="-mx-4 flex gap-2 overflow-x-auto px-4 pb-1 md:mx-0 md:flex-wrap md:px-0">
        {SHOW.map((s) => (
          <button key={s.key} type="button" aria-pressed={show === s.key} onClick={() => set('show', s.key === 'all' ? '' : s.key)}
            className={cx('inline-flex min-h-11 shrink-0 items-center rounded-full border px-4 text-[13.5px] font-medium transition-colors', show === s.key ? 'border-accent bg-accent-soft text-accent-ink' : 'border-border bg-surface text-text hover:border-muted/50')}>
            {s.label}
          </button>
        ))}
      </div>

      <div className="mt-4 mb-4 flex items-center gap-2">
        <Button variant="secondary" aria-label="Two weeks earlier" className="size-11 px-0" onClick={() => go(addDays(start, -SPAN))}><IconChevron size={16} className="rotate-180" /></Button>
        <h2 className="min-w-0 flex-1 text-center font-display text-[18px] font-medium md:flex-none md:px-2" aria-live="polite">{fmtShortDay(start)} to {fmtShortDay(end)}</h2>
        <Button variant="secondary" aria-label="Two weeks later" className="size-11 px-0" onClick={() => go(addDays(start, SPAN))}><IconChevron size={16} /></Button>
        {start !== monday(today) && <Button variant="ghost" className="h-11" onClick={() => go(monday(today))}>Today</Button>}
      </div>

      {error && !fresh ? (
        <EmptyState icon={<IconAlert size={20} />} title="The calendar didn't load." description={error} action={<Button onClick={() => setAttempt(attempt + 1)}>Retry</Button>} />
      ) : !fresh ? (
        <div role="status" aria-label="Loading the calendar" className="space-y-3">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-24 w-full" />)}</div>
      ) : (
        <>
          <div className="lg:hidden">
            {ahead.length === 0 ? <Nothing show={show} mine={Boolean(calendar && calendar.holding.length + calendar.watching.length)} /> : (
              <div className="space-y-5">
                {ahead.map((d) => (
                  <section key={d.day} aria-label={fmtEventDay(d.day)}>
                    <h3 className="mb-2 flex items-baseline justify-between px-1 text-[13px]">
                      <span className="font-medium text-text">{fmtEventDay(d.day)}</span>
                      <span className={d.day === today ? 'font-medium text-accent-ink' : 'text-muted'}>{relativeDay(d.day, today)}</span>
                    </h3>
                    <DayList events={d.events} grouped={show === 'all'} whys={whys} onSetDate={setEditing} />
                  </section>
                ))}
              </div>
            )}
          </div>
          <div className="hidden space-y-4 lg:block">
            {days.length === 0 && <Nothing show={show} mine={Boolean(calendar && calendar.holding.length + calendar.watching.length)} />}
            {days.length > 0 && [start, addDays(start, 7)].map((week) => <WeekGrid key={week} start={week} days={days} today={today} whys={whys} onSetDate={setEditing} />)}
          </div>
        </>
      )}

      {calendar && <Reminders on={calendar.reminders} />}
      {calendar && calendar.missing.length > 0 && (
        <p className="mt-4 text-[12.5px] leading-relaxed text-muted">
          Not on this calendar yet:{' '}
          {calendar.missing.map((m, i) => (
            <span key={m.title}>
              {i > 0 && '; '}
              {m.source ? <a href={m.source} target="_blank" rel="noreferrer" className="tap text-accent-ink underline underline-offset-2">{m.title}</a> : m.title} after {fmtShortDay(m.last)}
            </span>
          ))}. Check there.
        </p>
      )}
      <ExchangeChanges />
      {report && <DateDialog key={editing} report={report} onClose={() => setEditing('')} onSaved={() => setAttempt((n) => n + 1)} />}
    </div>
  )
}

/** A company outside the reader's own symbols: its event says all the dialog needs. */
function asReport(e?: CalendarEvent): EarningsReport | undefined {
  return e && { symbol: e.symbol, name: e.name, state: e.certainty === 'yours' ? 'yours' : e.certainty === 'estimated' ? 'estimated' : 'listed', why: '', event: e }
}

/** A day's events. Among everything, the results of companies the reader has nothing to do with fold into one line. */
function DayList({ events, grouped, whys, onSetDate }: { events: CalendarEvent[]; grouped: boolean; whys: Record<string, string>; onSetDate: (symbol: string) => void }) {
  const [all, setAll] = useState(false)
  const others = events.filter((e) => e.kind === 'earnings' && !e.mine)
  const fold = grouped && !all && others.length > 3
  const row = (e: CalendarEvent) => <EventRow key={e.id} event={e} why={whys[e.id]} onSetDate={e.symbol && !isPast(e) ? () => onSetDate(e.symbol) : undefined} />
  return (
    <Card className="overflow-hidden">
      <ul className="divide-y divide-border">
        {(fold ? events.filter((e) => !others.includes(e)) : events).map(row)}
        {fold && (
          <li>
            <button type="button" onClick={() => setAll(true)} className="min-h-11 w-full px-4 py-2.5 text-left text-[13.5px] text-muted hover:bg-surface-2/60">
              <span className="font-medium text-accent-ink">{others.length} other companies report:</span> {others.slice(0, 4).map((e) => e.name).join(', ')}{others.length > 4 && ' and more'}
            </button>
          </li>
        )}
      </ul>
    </Card>
  )
}

function Nothing({ show, mine }: { show: string; mine: boolean }) {
  return show === 'mine' ? (
    <EmptyState title="Nothing of yours in these two weeks." description={mine ? 'None of what you hold or watch has a known report date here.' : 'Hold a stock, set an alert on one or save an idea, and its reports show up here.'} />
  ) : (
    <EmptyState title="Nothing in these two weeks." description="Try another filter, or go two weeks on." />
  )
}

const some = (rs: EarningsReport[]) => rs.slice(0, 3).map((r) => r.symbol).join(', ') + (rs.length > 3 ? ` and ${rs.length - 3} more` : '')

/** What the reader has at stake without a known date: never left out in silence. */
function Unknown({ reports, holding, onSet }: { reports: EarningsReport[]; holding: string[]; onSet: (symbol: string) => void }) {
  if (reports.length === 0) return null
  const held = reports.filter((r) => holding.includes(r.symbol))
  const list = [...held, ...reports.filter((r) => !held.includes(r))]
  const whys = [...new Set(list.map((r) => r.why))] // not read yet is not the same as nobody knows
  return (
    <section aria-label="Report dates not known" className="mb-5 rounded-[14px] border border-accent/50 bg-accent-soft px-4 py-3">
      <h2 className="flex items-center gap-2 text-[14px] font-medium text-accent-ink"><IconAlert size={16} className="shrink-0" /> Report dates not known</h2>
      <p className="mt-1 text-[13px] leading-relaxed text-text">{whys.map((why) => whys.length === 1 ? `${why} ` : `${some(list.filter((r) => r.why === why))}: ${why} `)}Look it up, then add the date to be reminded.</p>
      <ul className="mt-2 flex flex-wrap gap-2">
        {list.slice(0, 12).map((r) => (
          <li key={r.symbol}>
            <button type="button" onClick={() => onSet(r.symbol)} className="inline-flex min-h-11 items-center gap-2 rounded-lg border border-border bg-surface px-3 text-[13px] text-text hover:border-muted/50">
              <span className="font-mono font-medium">{r.symbol}</span>
              {held.includes(r) && <span className="text-muted">held</span>}
              <span className="font-medium text-accent-ink">Add date</span>
            </button>
          </li>
        ))}
      </ul>
      {list.length > 12 && <p className="mt-2 text-[12.5px] text-muted">and {list.length - 12} more you watch</p>}
    </section>
  )
}

function Reminders({ on: initial }: { on: boolean }) {
  const id = useId()
  const [on, setOn] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  useEffect(() => setOn(initial), [initial])
  async function change(next: boolean) {
    setOn(next)
    setBusy(true)
    setError('')
    try {
      setOn((await calendarApi.remind(next)).on)
    } catch (err) {
      setOn(!next)
      setError(errorMessage(err, "Couldn't change the reminders."))
    }
    setBusy(false)
  }
  return (
    <Card className="relative isolate mt-6 flex min-h-11 items-start gap-3 p-4">
      <input id={id} type="checkbox" className="relative z-1 mt-0.5 size-4 shrink-0 accent-accent" checked={on} disabled={busy} aria-describedby={`${id}-hint`} onChange={(e) => void change(e.target.checked)} />
      <div className="min-w-0 flex-1 text-sm">
        <label htmlFor={id} className="block font-medium before:absolute before:inset-0">Remind me the day before and an hour before</label>
        <p id={`${id}-hint`} className="mt-0.5 text-[13px] leading-snug text-muted">
          For results of what you hold, and for Fed decisions, US inflation and US jobs while you hold anything. It comes to the bell and to the channels you turned on in Account.
        </p>
        {error && <p role="alert" className="mt-1.5 text-[13px] text-down">{error}</p>}
      </div>
    </Card>
  )
}
