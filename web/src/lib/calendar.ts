// The event calendar (docs/API-CONTRACT.md "Event calendar"): the types, the client, and the words its views share.
import { get, qs, request } from './api'
import { fmtPct } from './format'

export type EventKind = 'earnings' | 'macro' | 'holiday' | 'halfDay' | 'expiry'
export type EventWhen = 'exact' | 'before' | 'after' | 'day'
export type Certainty = 'published' | 'ruled' | 'listed' | 'estimated' | 'yours'
export type Session = '' | 'before' | 'after'

export type Moves = {
  of: string // "NVDA", or "S&P 500"
  n: number
  medianPct: number
  largestPct: number // signed
  largestDay: string
  over: number // trading days each move spans
  past: { day: string; pct: number }[]
}
export type Liquidation = { held: 'real' | 'paper' | ''; side: 'long' | 'short'; leverage: number; pct: number }

export type CalendarEvent = {
  id: string
  kind: EventKind
  key: string
  title: string
  about: string
  symbol: string
  name: string
  day: string // where it happens
  at: string
  when: EventWhen
  certainty: Certainty
  from: string // an estimate's window
  to: string
  major: boolean
  mine: boolean
  region: string
  venues: { code: string; city: string; closes: string }[]
  source: string
  sourceUrl: string
  moves: Moves | null
  liquidation: Liquidation | null
}
export type EarningsReport = { symbol: string; name: string; state: 'yours' | 'listed' | 'estimated' | 'unknown' | 'none'; why: string; event: CalendarEvent | null }
export type Calendar = {
  from: string
  to: string
  events: CalendarEvent[]
  holding: string[]
  watching: string[]
  reports: EarningsReport[]
  missing: { title: string; who: string; source: string; last: string }[]
  reminders: boolean
}

export const calendarApi = {
  /** `symbols` limits the earnings (none for an empty list); `mine` to what the user holds or watches. */
  read: (q: { from: string; to: string; symbols?: string[]; mine?: boolean }, signal?: AbortSignal) =>
    get<Calendar>(`/api/calendar${qs({ from: q.from, to: q.to, mine: q.mine ? 'true' : undefined })}${q.symbols ? `&symbols=${encodeURIComponent(q.symbols.join(','))}` : ''}`, signal),
  remind: (on: boolean) => request<{ on: boolean }>('PUT', '/api/calendar/reminders', { on }),
  setDate: (symbol: string, day: string, session: Session) => request<EarningsReport>('PUT', `/api/calendar/earnings/${encodeURIComponent(symbol)}`, { day, session }),
  clearDate: (symbol: string) => request<EarningsReport>('DELETE', `/api/calendar/earnings/${encodeURIComponent(symbol)}`),
}

// Dates are "YYYY-MM-DD" strings: a calendar day, with no zone to shift it.

/** The day it is for the reader at an instant. */
export function localDay(at: Date | string = new Date()): string {
  const d = new Date(at)
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}
export function addDays(day: string, n: number): string {
  const d = new Date(`${day}T00:00:00Z`)
  d.setUTCDate(d.getUTCDate() + n)
  return d.toISOString().slice(0, 10)
}
export const daysBetween = (a: string, b: string) => Math.round((Date.parse(b) - Date.parse(a)) / 86_400_000)
/** The Monday of a day's week. */
export const monday = (day: string) => addDays(day, -((new Date(`${day}T00:00:00Z`).getUTCDay() + 6) % 7))

/** The reader's day an event belongs to. One without an hour keeps the date of where it happens. */
export const eventDay = (e: CalendarEvent) => (e.when === 'day' ? e.day : localDay(e.at))

/**
 * The day between from and to an event is shown on; '' when it has none there. An estimate stands on its likeliest day,
 * or on the nearest one its window still has, so that a report which may come this week is never missing from it.
 */
export function shownDay(e: CalendarEvent, from: string, to: string, today = localDay()): string {
  let day = eventDay(e)
  if (e.certainty === 'estimated') {
    const first = [e.from, from, today].sort()[2]
    const last = e.to < to ? e.to : to
    if (first > last) return ''
    day = day < first ? first : day > last ? last : day
  }
  return day >= from && day <= to ? day : ''
}

const part = (day: string, o: Intl.DateTimeFormatOptions) => new Date(`${day}T00:00:00Z`).toLocaleDateString('en-US', { timeZone: 'UTC', ...o })
/** "Wed, Jan 13" */
export const fmtEventDay = (day: string) => part(day, { weekday: 'short', month: 'short', day: 'numeric' })
export const fmtShortDay = (day: string) => part(day, { month: 'short', day: 'numeric' })
export const weekdayOf = (day: string) => part(day, { weekday: 'short' })

/** "Today", "Tomorrow", "in 5 days", "3 days ago" */
export function relativeDay(day: string, today = localDay()): string {
  const n = daysBetween(today, day)
  if (n === 0) return 'Today'
  if (n === 1) return 'Tomorrow'
  if (n === -1) return 'Yesterday'
  return n > 0 ? `in ${n} days` : `${-n} days ago`
}

const clock = (at: string) => new Date(at).toLocaleTimeString('en-US', { hour: 'numeric', minute: '2-digit' })
/** The reader's own time: "8:30 PM", "before 9:30 PM", "after 4:00 AM"; '' when only the date is known. */
export function eventTime(e: CalendarEvent): string {
  if (e.when === 'day') return ''
  return e.when === 'exact' ? clock(e.at) : `${e.when} ${clock(e.at)}`
}

export const isPast = (e: CalendarEvent, today = localDay()) => e.certainty !== 'estimated' && eventDay(e) < today
/** "between Feb 24 and Mar 2" */
export const windowText = (e: CalendarEvent) => (e.from === e.to ? `on ${fmtShortDay(e.from)}` : `between ${fmtShortDay(e.from)} and ${fmtShortDay(e.to)}`)

export type EventDay = { day: string; events: CalendarEvent[] }

/** The events of the reader's days from through to; a day without any is left out. */
export function byDay(events: CalendarEvent[], from: string, to: string): EventDay[] {
  const days = new Map<string, CalendarEvent[]>()
  for (const e of events) {
    const day = shownDay(e, from, to)
    if (day) days.set(day, [...(days.get(day) ?? []), e])
  }
  return [...days].sort(([a], [b]) => (a < b ? -1 : 1)).map(([day, list]) => ({ day, events: list }))
}

export const SHOW = [
  { key: 'all', label: 'Everything' },
  { key: 'mine', label: 'Mine' },
  { key: 'earnings', label: 'Earnings' },
  { key: 'macro', label: 'Macro' },
  { key: 'holidays', label: 'Holidays' },
] as const
export type Show = (typeof SHOW)[number]['key']

export function shows(e: CalendarEvent, show: Show): boolean {
  switch (show) {
    case 'mine':
      return e.mine
    case 'earnings':
      return e.kind === 'earnings'
    case 'macro':
      return e.kind === 'macro' || e.kind === 'expiry'
    case 'holidays':
      return e.kind === 'holiday' || e.kind === 'halfDay'
  }
  return true
}

const pct = (n: number) => fmtPct(Math.abs(n), { decimals: 1 })

/** "Moved 7.1% on the median of its last 8 reports"; null without a past. */
export function movesText(e: CalendarEvent): string | null {
  const m = e.moves
  if (!m) return null
  const last = m.n === 1 ? 'the last' : `the median of the last ${m.n}`
  return e.kind === 'earnings' ? `Moved ${pct(m.medianPct)} on ${last === 'the last' ? 'its last report' : `the median of its last ${m.n} reports`}` : `S&P 500 moved ${pct(m.medianPct)} on ${last}`
}

/** What a usual report would do to a leveraged position, and whether that reaches the liquidation. */
export function dangerText(e: CalendarEvent): { text: string; past: boolean } | null {
  const { moves: m, liquidation: l } = e
  if (!l) return null
  if (l.held && l.pct <= 0) return { text: `Your ${l.held} ${l.side} is past its liquidation price.`, past: true }
  const where = l.held ? `Your ${l.held} ${l.side} is liquidated ${pct(l.pct)} away.` : `At ${l.leverage}× a new ${l.side} is liquidated ${pct(l.pct)} away.`
  if (!m) return { text: `${where} How far it moves on a report isn't known here.`, past: false }
  const past = m.medianPct >= l.pct
  const top = Math.abs(m.largestPct)
  const then = past ? 'A usual report moves it further than that.' : top >= l.pct ? 'A usual report stays inside that; the largest one did not.' : 'None of those reports moved it that far.'
  return { text: `${where} ${then}`, past }
}

export function certaintyText(e: CalendarEvent): string {
  switch (e.certainty) {
    case 'estimated':
      return `Estimate: ${fmtShortDay(e.from)} to ${fmtShortDay(e.to)}`
    case 'ruled':
      return e.kind === 'expiry' ? '' : 'By the usual rule'
    case 'listed':
      return isPast(e) ? '' : 'May still move'
    case 'yours':
      return 'Your date'
  }
  return ''
}
