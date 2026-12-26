// The mock's exit review (contract "Trading journal"): what the price did after a trade of mock-journal.ts ended.
// POST /__e2e/exit-fixture adds one liquidated trade to the journal, and says how far its 20 days have come.
import type { journal } from '../src/lib/journal'
import { exitInWindow, exitReview, exitSummary, liquidated, verdictOf } from '../src/test/exits'
import { journalTrade, journalTrades } from '../src/test/journal'
import type { State } from './mock-api'
import { booksOf } from './mock-journal'

type Api = typeof journal
type Res<K extends keyof Api> = Awaited<ReturnType<Api[K]>>
type Ctx = { s: State; body: any; q: URLSearchParams; id: string }
type On = (method: string, path: string, handler: (c: Ctx) => unknown, status?: number) => void
type Fail = new (status: number, code: string, message: string) => Error

export const EXIT_TRADE = 'p_33333333-0000-4000-8000-000000000001'
const inWindow = new WeakSet<State>()

export function registerExitReview(on: On, Fail: Fail) {
  on('GET', '/api/journal/trades/:id/exit', ({ s, id }): Res<'exit'> => {
    const { trades, real } = booksOf(s)
    const t = [...trades, ...real].find((x) => x.id === id)
    if (!t) throw new Fail(404, 'not_found', 'Not found.')
    if (id === EXIT_TRADE) return { exit: inWindow.has(s) ? exitInWindow() : exitReview() }
    return { exit: exitReview({ status: 'unknown', reason: 'candles', verdict: verdictOf('unknown', { text: 'There are no prices for that time.' }), days: [], rungs: [], asOf: null, over: false, notes: [] }) }
  })
  on('GET', '/api/journal/exits', ({ s, q }): Res<'exits'> => {
    const real = q.get('account') === 'real'
    return exitSummary(real ? booksOf(s).real : booksOf(s).trades, { account: real ? 'real' : 'paper' })
  })
  on('POST', '/__e2e/exit-fixture', ({ s, body }) => {
    booksOf(s).trades = [...journalTrades(body.trades ?? 60), journalTrade({ id: EXIT_TRADE, ...liquidated() })]
    if (body.inWindow) inWindow.add(s)
    return {}
  })
}
