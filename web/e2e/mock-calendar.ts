// The event calendar for the mock API. fixtures/calendar.json was recorded from the real handler as of 4 January 2027
// (real holidays and central-bank dates, invented reports and moves): tests that want events set the clock to that week.
import type { Calendar, CalendarEvent, EarningsReport, Session } from '../src/lib/calendar'
import raw from './fixtures/calendar.json' with { type: 'json' }

const fixture = raw as unknown as { events: CalendarEvent[]; reports: EarningsReport[]; missing: Calendar['missing'] }
const HOLDING = ['MSFT', 'NVDA', 'TSM']

type Mine = { reminders: boolean; own: Map<string, { day: string; session: Session }> }
const owners = new WeakMap<object, Mine>()
const mine = (s: object): Mine => {
  let m = owners.get(s)
  if (!m) owners.set(s, (m = { reminders: false, own: new Map() }))
  return m
}

type Ctx = { s: object; body: any; q: URLSearchParams; id: string }
type On = (method: string, path: string, handler: (c: Ctx) => unknown, status?: number) => unknown
type Fail = (status: number, code: string, message: string) => Error

function report(m: Mine, symbol: string): EarningsReport | null {
  const r = fixture.reports.find((x) => x.symbol === symbol)
  if (!r) return null
  const listed = fixture.events.find((e) => e.symbol === symbol) ?? null
  const own = m.own.get(symbol)
  if (!own) return { ...r, event: listed }
  const like = fixture.events.find((e) => e.kind === 'earnings')!
  // New York's bells in winter.
  const at = `${own.day}T${{ '': '05:00', before: '14:30', after: '21:00' }[own.session]}:00Z`
  const event: CalendarEvent = { ...(listed ?? { ...like, moves: null }), id: `earnings:${symbol}:${own.day}`, key: symbol, symbol, name: r.name, title: `${r.name} reports results`,
    day: own.day, at, when: own.session || 'day', certainty: 'yours', from: '', to: '', source: 'you', sourceUrl: '', mine: HOLDING.includes(symbol) }
  return { ...r, state: 'yours', why: '', event }
}

export function registerCalendar(on: On, fail: Fail) {
  on('GET', '/api/calendar', ({ s, q }): Calendar => {
    const m = mine(s)
    const from = q.get('from') ?? '', to = q.get('to') ?? ''
    if (!/^\d{4}-\d\d-\d\d$/.test(from) || !/^\d{4}-\d\d-\d\d$/.test(to) || from > to) throw fail(400, 'bad_request', 'from and to must be dates.')
    const asked = q.has('symbols') ? q.get('symbols')!.split(',').filter(Boolean) : q.get('mine') ? HOLDING : null
    const inRange = (e: CalendarEvent) => (e.to || e.day) >= from && (e.from || e.day) <= to
    const reports = (asked ?? HOLDING).map((x) => report(m, x)).filter((r) => r != null)
    const earnings = asked ? reports.map((r) => r.event) : fixture.reports.map((r) => report(m, r.symbol)!.event)
    const events = [...fixture.events.filter((e) => e.kind !== 'earnings'), ...earnings].filter((e) => e != null && inRange(e)) as CalendarEvent[]
    events.sort((a, b) => a.at.localeCompare(b.at))
    return { from, to, events, holding: HOLDING, watching: [], reports, missing: fixture.missing.filter((x) => x.last < to), reminders: m.reminders }
  })
  on('PUT', '/api/calendar/reminders', ({ s, body }) => ({ on: (mine(s).reminders = Boolean(body.on)) }))
  on('PUT', '/api/calendar/earnings/:id', ({ s, body, id }) => {
    if (!fixture.reports.some((r) => r.symbol === id)) throw fail(404, 'not_found', 'No company by that symbol.')
    mine(s).own.set(id, { day: String(body.day), session: body.session })
    return report(mine(s), id)
  })
  on('DELETE', '/api/calendar/earnings/:id', ({ s, id }) => {
    mine(s).own.delete(id)
    return report(mine(s), id)
  })
}
