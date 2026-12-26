// The mock's trading journal (contract "Trading journal"). A session starts with an empty one, so no other spec meets
// the question after a close; POST /__e2e/journal-fixture fills it.
import { randomUUID } from 'node:crypto'
import type { journal, JournalSettings, JournalTrade, Review } from '../src/lib/journal'
import { countsOf, fillsOf, JOURNAL_NOW, journalTrade, journalTrades, note, reviewOf, SETUPS, statsOf, weekOf } from '../src/test/journal'
import type { State } from './mock-api'

type Api = typeof journal
type Res<K extends keyof Api> = Awaited<ReturnType<Api[K]>>
type Ctx = { s: State; body: any; q: URLSearchParams; id: string }
type On = (method: string, path: string, handler: (c: Ctx) => unknown, status?: number) => void
type Fail = new (status: number, code: string, message: string) => Error

type Mock = { trades: JournalTrade[]; real: JournalTrade[]; settings: JournalSettings; reviews: Review[]; ask: string; polls: number }
const mocks = new WeakMap<State, Mock>()
export const of = (s: State) => {
  if (!mocks.has(s)) mocks.set(s, { trades: [], real: [], settings: { setups: [...SETUPS], prompt: true }, reviews: [], ask: '', polls: 0 })
  return mocks.get(s)!
}

/** Its trades, for mock-exit-review.ts. */
export const booksOf = (s: State): Pick<Mock, 'trades' | 'real'> => of(s)

export function seedJournal(s: State, scenario: 'many' | 'few' | 'real' | 'ask') {
  const m = of(s)
  m.trades = journalTrades(scenario === 'few' ? 8 : 34)
  if (scenario === 'real') {
    const real = { account: 'real', venue: 'Main', stop: null, stopFrom: '', stopsKnown: false, riskUsd: null, r: null, note: null, source: 'exchange', exitSource: 'exchange' } as const
    m.real = [
      journalTrade({ ...real, id: 'r_popdex:9f2c:3', symbol: 'BTC', status: 'open', closedAt: null, exit: null, exitSource: '', openQty: 0.1, qty: 0.1, entry: 84_000, notional: 8400, gross: 0, fees: 4, funding: -1, pnl: -5, pnlPct: -0.06, fills: 1, leverage: 5, openedAt: '2026-12-17T08:00:00Z' }),
      journalTrade({ ...real, id: 'r_popdex:9f2c:1', pnl: -64, gross: -52, fees: 10, feesMissing: true, exitSource: 'stop_order' }),
      journalTrade({ ...real, id: 'r_popdex:9f2c:0', symbol: 'SOL', status: 'partial', partial: true, closedAt: null, exit: null, exitSource: '', openedAt: '2026-12-02T10:00:00Z', holdSec: 0, qty: 20, openQty: 20, entry: 200, notional: 4000, pnl: -2, fees: 2, funding: 0, gross: 0, excursion: { status: 'unknown', reason: 'partial', bar: '', best: null, worst: null, bestPct: null, worstPct: null, bestR: null, worstR: null, keptPct: null } }),
    ]
  }
  if (scenario === 'ask') m.ask = m.trades[1].id
}

export function registerJournal(on: On, Fail: Fail) {
  const bad = (message: string): never => { throw new Fail(400, 'bad_request', message) }
  const missing = (): never => { throw new Fail(404, 'not_found', 'Not found.') }
  const book = (s: State, q: URLSearchParams) => (q.get('account') === 'real' ? of(s).real : of(s).trades)
  const picked = (s: State, q: URLSearchParams) =>
    book(s, q).filter((t) => {
      const day = new Date(t.closedAt ?? t.openedAt).toLocaleDateString('en-CA', { timeZone: q.get('tz') || 'UTC' })
      return (!q.get('status') || q.get('status') === t.status) && (!q.get('symbol') || q.get('symbol') === t.symbol) && (!q.get('side') || q.get('side') === t.side) &&
        (!q.get('setup') || q.get('setup') === (t.note?.setup || 'none')) && (!q.get('from') || day >= q.get('from')!) && (!q.get('to') || day <= q.get('to')!)
    })
  const counts = (s: State) => countsOf(of(s).trades, of(s).real)
  const find = (s: State, id: string) => [...of(s).trades, ...of(s).real].find((t) => t.id === id) ?? missing()

  on('GET', '/api/journal/trades', ({ s, q }): Res<'trades'> => {
    const all = picked(s, q)
    const from = q.get('before') ? all.findIndex((t) => t.id === q.get('before')) + 1 : 0
    const limit = Number(q.get('limit') || 50)
    const trades = all.slice(from, from + limit)
    return { trades, nextCursor: all.length > from + limit ? trades.at(-1)!.id : null, total: all.length, counts: counts(s), measuring: 0, skipped: 0 }
  })
  on('GET', '/api/journal/trades.csv', ({ s, q }) => picked(s, q).map((t) => t.id))
  on('GET', '/api/journal/trades/:id', ({ s, id }): Res<'trade'> => {
    const trade = find(s, id)
    return { trade, fills: fillsOf(trade), levels: [], setups: of(s).settings.setups }
  })
  on('PATCH', '/api/journal/trades/:id/note', ({ s, id, body }): Res<'note'> => {
    const t = find(s, id)
    if (body.setup?.length > 40) bad('A setup tag can have at most 40 characters.')
    t.note = { ...(t.note ?? note()), ...body, updatedAt: JOURNAL_NOW }
    if (id === of(s).ask && (body.skipped || body.rating || body.feeling)) of(s).ask = ''
    return { trade: t }
  })
  on('GET', '/api/journal/stats', ({ s, q }): Res<'stats'> => statsOf(picked(s, q), counts(s), {
    account: q.get('account') === 'real' ? 'real' : 'paper',
    accounts: q.get('account') === 'real' && of(s).real.length ? [{ name: 'Main', venue: 'binance', since: '2026-12-02T10:00:00Z', reading: false, limited: false, problem: '', syncedAt: JOURNAL_NOW }] : [],
  }))
  on('GET', '/api/journal/settings', ({ s }): Res<'settings'> => ({ settings: of(s).settings }))
  on('PUT', '/api/journal/settings', ({ s, body }): Res<'saveSettings'> => {
    if (body.setups.length > 20) bad('You can keep at most 20 setup tags.')
    of(s).settings = { setups: body.setups, prompt: body.prompt }
    return { settings: of(s).settings }
  })
  on('GET', '/api/journal/prompt', ({ s }): Res<'prompt'> => {
    const m = of(s)
    return { trade: (m.settings.prompt && m.trades.find((t) => t.id === m.ask)) || null, setups: m.settings.setups }
  })
  on('GET', '/api/journal/week', ({ s, q }): Res<'week'> => {
    const m = of(s)
    for (const r of m.reviews) if (r.status === 'running' && ++m.polls > 2) Object.assign(r, reviewOf(weekOf(m.trades, r.weekStart), { id: r.id })) // written by the third look
    return weekOf(book(s, q), q.get('start') || '2026-12-14', m.reviews)
  })
  on('GET', '/api/journal/reviews', ({ s }): Res<'reviews'> => ({ reviews: of(s).reviews, nextCursor: null }))
  on('POST', '/api/journal/reviews', ({ s, body }): Res<'startReview'> => {
    const m = of(s)
    if (m.reviews.some((r) => r.status === 'running')) throw new Fail(409, 'conflict', 'A review is already being written. It takes about a minute.')
    const week = weekOf(m.trades, body.weekStart)
    if (!week.trades.length) bad('No trade closed in that week, so there is nothing to review.')
    s.credits = { ...s.credits, used: s.credits.used + 2 }
    const review = reviewOf(week, { id: randomUUID(), status: 'running', review: null, completedAt: null })
    m.reviews.unshift(review)
    m.polls = 0
    return { review, credits: s.credits }
  }, 202)
  on('GET', '/api/journal/reviews/:id', ({ s, id }): Res<'review'> => ({ review: of(s).reviews.find((r) => r.id === id) ?? missing() }))
  on('DELETE', '/api/journal/reviews/:id', ({ s, id }) => { of(s).reviews = of(s).reviews.filter((r) => r.id !== id) }, 204)
  on('POST', '/__e2e/journal-fixture', ({ s, body }) => { seedJournal(s, body.scenario); return {} })
}
