// The mock's "how sure are you?" (contract "How sure you were"): the answer on an open trade, and journals with answers.
import type { JournalTrade } from '../src/lib/journal'
import type { saySure } from '../src/lib/sure'
import { JOURNAL_NOW, journalTrade, journalTrades } from '../src/test/journal'
import { LEVELS } from '../src/test/sure'
import type { State } from './mock-api'
import { of } from './mock-journal'

type On = (method: string, path: string, handler: (c: { s: State; body: any; id: string }) => unknown, status?: number) => void
type Fail = new (status: number, code: string, message: string) => Error

const MINUTE = 60_000
const from = (iso: string, ms: number) => new Date(Date.parse(iso) + ms).toISOString()

/** 34 closed trades with answers (8 when early), and one opened two minutes ago that can still be answered. */
function answered(early: boolean): JournalTrade[] {
  const said = [80, 80, 60, 80, 90, 70, 80, 60, 80, 50] as const
  const [open, ...closed] = journalTrades(early ? 8 : 34)
  const openedAt = from(JOURNAL_NOW, -2 * MINUTE)
  return [
    { ...open, openedAt, holdSec: 120, sureUntil: from(openedAt, 5 * MINUTE) },
    ...closed.map((t, i) => ({ ...t, sure: { pct: said[i % said.length], at: t.openedAt } })),
  ]
}

export function registerSure(on: On, Fail: Fail) {
  on('PUT', '/api/journal/trades/:id/sure', ({ s, id, body }): Awaited<ReturnType<typeof saySure>> => {
    const t = [...of(s).trades, ...of(s).real].find((x) => x.id === id)
    if (!t) throw new Fail(404, 'not_found', 'Not found.')
    if (body.pct !== null && !LEVELS.includes(body.pct)) throw new Fail(400, 'bad_request', 'sure must be 30, 40, 50, 60, 70, 80 or 90.')
    if (!t.sureUntil) throw new Fail(409, 'conflict', 'This can only be said or changed in the first 5 minutes after the trade opened.')
    t.sure = body.pct === null ? null : { pct: body.pct, at: JOURNAL_NOW }
    return { trade: t }
  })
  on('POST', '/__e2e/sure-fixture', ({ s, body }) => {
    const m = of(s)
    m.trades = answered(body.early)
    // On the real side: one just read from an exchange, still open.
    m.real = [journalTrade({ id: 'r_popdex:9f2c:7', account: 'real', venue: 'Main', symbol: 'BTC', status: 'open', openedAt: from(JOURNAL_NOW, -20 * MINUTE), closedAt: null, exit: null, exitSource: '', openQty: 0.1, qty: 0.1, entry: 84_000, notional: 8400, pnl: -4, fees: 4, funding: 0, gross: 0, r: null, stop: null, stopFrom: '', riskUsd: null, stopsKnown: false, source: 'exchange', sureUntil: from(JOURNAL_NOW, 40 * MINUTE) })]
    return {}
  })
}
