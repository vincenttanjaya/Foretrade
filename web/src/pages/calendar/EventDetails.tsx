import { Link } from 'react-router'
import { IconExternal } from '../../components/ui/icons'
import { PriceChange } from '../../components/ui/PriceChange'
import { dangerText, fmtShortDay, type CalendarEvent } from '../../lib/calendar'
import { cx } from '../../lib/cx'
import { fmtDate, fmtPct } from '../../lib/format'

const CERTAINTY: Record<CalendarEvent['certainty'], string> = {
  published: 'Published by',
  ruled: 'Worked out from a rule of',
  listed: 'Listed by',
  estimated: 'Worked out from',
  yours: 'Entered by',
}

/** What an event is, how far prices moved on it before, and what that does to a leveraged position. */
export function EventDetails({ event: e, why, onSetDate }: { event: CalendarEvent; why?: string; onSetDate?: () => void }) {
  const danger = dangerText(e)
  const m = e.moves
  return (
    <div className="space-y-3 text-[13.5px] leading-relaxed text-text">
      <p className="text-muted">{e.about}</p>
      {e.venues.length > 0 && e.kind === 'halfDay' && (
        <ul className="flex flex-wrap gap-x-4 gap-y-1 text-[13px]">
          {e.venues.map((v) => <li key={v.code}>{v.city} <span className="font-mono text-muted tabular-nums">{v.closes}</span></li>)}
        </ul>
      )}
      {danger && <p className={cx('rounded-lg px-3 py-2', danger.past ? 'bg-down/10 text-down' : 'bg-surface-2')}>{danger.text}</p>}
      {m && (
        <div>
          <p>
            {m.of} on {m.n === 1 ? 'the last one' : `the last ${m.n}`}: median {fmtPct(m.medianPct, { decimals: 1 })}, largest {fmtPct(Math.abs(m.largestPct), { decimals: 1 })}
            {' '}({fmtDate(m.largestDay)}){m.over > 1 && ', over two trading days, since the hour of the reports isn’t known'}.
          </p>
          <ul aria-label={`${m.of} on past days`} className="mt-2 grid grid-cols-4 gap-1.5 sm:grid-cols-8">
            {m.past.map((x) => (
              <li key={x.day} className="rounded-md bg-surface-2 px-1.5 py-1 text-center">
                <span className="block text-[11px] text-muted" title={fmtDate(x.day)}>{fmtShortDay(x.day)}</span>
                <PriceChange value={x.pct} decimals={1} className="text-[12.5px]" />
              </li>
            ))}
          </ul>
        </div>
      )}
      <p className="text-[12.5px] text-muted">
        {why ? `${why} ` : `${CERTAINTY[e.certainty]} ${e.source || 'the exchanges'}. `}
        {e.sourceUrl && (
          <a href={e.sourceUrl} target="_blank" rel="noreferrer" className="tap inline-flex items-center gap-1 text-accent-ink hover:underline">
            Check the source <IconExternal size={12} />
          </a>
        )}
      </p>
      {e.symbol && (
        <div className="flex flex-wrap gap-x-5">
          <Link to={`/trade/${encodeURIComponent(e.symbol)}`} className="inline-flex min-h-11 items-center font-medium text-accent-ink hover:underline">Open the chart</Link>
          <Link to={`/hold?symbol=${encodeURIComponent(e.symbol)}`} className="inline-flex min-h-11 items-center font-medium text-accent-ink hover:underline">Would a position survive?</Link>
          {onSetDate && e.certainty !== 'published' && (
            <button type="button" onClick={onSetDate} className="inline-flex min-h-11 items-center font-medium text-accent-ink hover:underline">
              {e.certainty === 'yours' ? 'Change the date' : 'I know the date'}
            </button>
          )}
        </div>
      )}
    </div>
  )
}
