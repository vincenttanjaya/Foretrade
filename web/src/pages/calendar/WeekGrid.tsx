import { useState } from 'react'
import { Card } from '../../components/ui/Card'
import { addDays, eventDay, eventTime, fmtEventDay, fmtShortDay, isPast, relativeDay, windowText, weekdayOf, type EventDay } from '../../lib/calendar'
import { cx } from '../../lib/cx'
import { EventDetails } from './EventDetails'

const FEW = 6 // events a cell shows before "more"

/** A Monday-to-Sunday week as columns (wide screens). A picked event opens in full under the grid. */
export function WeekGrid({ start, days, today, whys, onSetDate }: { start: string; days: EventDay[]; today: string; whys: Record<string, string>; onSetDate: (symbol: string) => void }) {
  const [picked, setPicked] = useState('')
  const [all, setAll] = useState('') // the day whose whole list shows
  const by = Object.fromEntries(days.map((d) => [d.day, d.events]))
  const week = Array.from({ length: 7 }, (_, i) => addDays(start, i))
  const chosen = week.flatMap((d) => by[d] ?? []).find((e) => e.id === picked)
  const panel = `event-${start}`
  return (
    <section aria-label={`Week of ${fmtShortDay(start)}`}>
      <Card className="grid grid-cols-[repeat(5,minmax(0,1fr))_repeat(2,minmax(0,0.62fr))] overflow-hidden">
        {week.map((day, i) => {
          const events = by[day] ?? []
          const shown = all === day ? events : events.slice(0, FEW)
          return (
            <div key={day} className={cx('min-h-40 min-w-0', i > 0 && 'border-l border-border', day < today && 'opacity-60', i > 4 && 'bg-surface-2/40')}>
              <h3 className={cx('border-b border-border px-2.5 py-2 text-[12.5px] font-medium', day === today ? 'bg-accent-soft text-accent-ink' : 'text-muted')}>
                <span className="font-mono uppercase">{weekdayOf(day)}</span> {day === today ? 'Today' : fmtShortDay(day)}
              </h3>
              <ul className="space-y-1 p-1.5">
                {shown.map((e) => (
                  <li key={e.id}>
                    <button type="button" aria-expanded={picked === e.id} aria-controls={picked === e.id ? panel : undefined} onClick={() => setPicked(picked === e.id ? '' : e.id)}
                      className={cx('block w-full rounded-md border-l-2 px-2 py-1.5 text-left transition-colors hover:bg-surface-2 pointer-coarse:min-h-11', e.mine ? 'border-l-accent bg-accent-soft/60' : e.major ? 'border-l-accent' : 'border-l-border', picked === e.id && 'bg-surface-2 ring-1 ring-accent')}>
                      {eventTime(e) && <span className="block font-mono text-[11px] text-muted tabular-nums">{eventTime(e)}</span>}
                      <span className="line-clamp-3 text-[12.5px] leading-snug text-text" title={e.title}>{e.title}</span>
                      {e.certainty === 'estimated' && <span className="block text-[11px] text-muted">{fmtShortDay(e.from)} to {fmtShortDay(e.to)}</span>}
                    </button>
                  </li>
                ))}
                {events.length > shown.length && (
                  <li><button type="button" onClick={() => setAll(day)} className="w-full rounded-md px-2 py-1.5 text-left text-[12px] font-medium text-accent-ink hover:bg-surface-2 pointer-coarse:min-h-11">{events.length - shown.length} more</button></li>
                )}
              </ul>
            </div>
          )
        })}
      </Card>
      {chosen && (
        <Card id={panel} className="mt-3 animate-fade-up p-5">
          <h3 className="font-display text-[19px] leading-snug font-medium">{chosen.title}</h3>
          <p className="mt-0.5 mb-3 text-[13px] text-muted">
            {chosen.certainty === 'estimated' ? `Some day ${windowText(chosen)}` : [fmtEventDay(eventDay(chosen)), relativeDay(eventDay(chosen), today), eventTime(chosen) && `${eventTime(chosen)} your time`].filter(Boolean).join(' · ')}
          </p>
          <EventDetails event={chosen} why={whys[chosen.id]} onSetDate={chosen.symbol && !isPast(chosen, today) ? () => onSetDate(chosen.symbol) : undefined} />
        </Card>
      )}
    </section>
  )
}
