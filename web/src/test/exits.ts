// What the API says about a closed trade's exit, shared by the page tests and the Playwright mock.
import type { ExitReview, ExitSummary, JournalTrade, Rung, Verdict } from '../lib/journal'
import { JOURNAL_NOW, winRange } from './journal'

const DAY = 86_400_000
export const verdictOf = (id: Verdict['id'], over: Partial<Verdict> = {}): Verdict => ({
  id,
  ...{
    stock: { title: 'The stock went against you', text: '20 trading days later NVDA was 6.4% below your entry. Less leverage would have lost too. At 5× the same position would stand at a loss of $518.20.', estimate: true },
    leverage: { title: 'The leverage took you out', text: 'NVDA came back: after 20 trading days it was 7.8% above your entry. At 5× the same position would have survived and stood at a gain of $612.40.', estimate: true },
    early: { title: 'You left early', text: '20 trading days later NVDA was 5.1% above your exit. Keeping the position would have made $408.00 more, before funding. At 5× it would have survived until then.', estimate: true },
    right: { title: 'The exit was right', text: 'The stock kept going against you: after 20 trading days NVDA was 4.2% below your exit. Keeping the position would have lost $336.00 more, before funding.', estimate: false },
    close: { title: 'It made no real difference', text: '20 trading days later NVDA was within 1% of your exit.', estimate: false },
    soon: { title: 'Too soon to say', text: 'It is judged on one price, the close of the 20th trading day after your exit. That is Jan 13.', estimate: false },
    unknown: { title: 'Not known', text: 'There is no price for the 20th day.', estimate: false },
  }[id],
  ...over,
})

const rung = (leverage: number, status: Rung['status'], pnl: number, over: Partial<Rung> = {}): Rung => ({ leverage, status, at: null, pnl, margin: leverage ? 8000 / leverage : 0, real: false, ...over })
const NOTES = [
  'Day 1 is the first session in New York that opens after your exit. Each price is the market’s own at that session’s close.',
  'Whether it would have lasted is an estimate, from hourly bars and the margin rules Hyperliquid has now. Only the position’s own margin counts, not the rest of the account, and your stop is left out.',
  'Funding after your exit is taken at the usual base rate.',
]

/** A 20× long of 8,000 dollars, liquidated on Nov 9, 2026 at 194; the price came back. */
export const liquidated = (over: Partial<JournalTrade> = {}): Partial<JournalTrade> => ({
  symbol: 'NVDA', side: 'long', leverage: 20, entry: 200, exit: 194, qty: 40, notional: 8000, gross: -240, fees: 12, funding: -3, pnl: -400, pnlPct: -5, exitSource: 'liquidation', stop: null, stopFrom: '', riskUsd: null, r: null, target: null,
  excursion: { status: 'measured', reason: '', bar: '1h', best: 201.4, worst: 194, bestPct: 0.7, worstPct: -3, bestR: null, worstR: null, keptPct: null },
  openedAt: '2026-11-06T15:00:00Z', closedAt: '2026-11-09T16:00:00Z', holdSec: 3 * 86_400 + 3600, ...over,
})

export const exitReview = (over: Partial<ExitReview> = {}): ExitReview => ({
  status: 'measured', reason: '', verdict: verdictOf('leverage'), exit: 194, qty: 40, exits: 1, unit: 'trading day', city: 'New York',
  days: [
    { day: 1, at: '2026-11-10T21:00:00Z', status: 'measured', price: 188.4, movePct: -2.89, usd: -224, held: 'no' },
    { day: 5, at: '2026-11-16T21:00:00Z', status: 'measured', price: 197.2, movePct: 1.65, usd: 128, held: 'no' },
    { day: 20, at: '2026-12-08T21:00:00Z', status: 'measured', price: 215.6, movePct: 11.13, usd: 864, held: 'no' },
  ],
  own: rung(20, 'liquidated', -400, { at: '2026-11-09T16:00:00Z', real: true }),
  rungs: [rung(1, 'survived', 612.4), rung(2, 'survived', 612.4), rung(3, 'survived', 612.4), rung(5, 'survived', 612.4), rung(10, 'liquidated', -780, { at: '2026-11-12T19:00:00Z' })],
  asOf: '2026-12-08T21:00:00Z', over: true, prices: { source: 'Hyperliquid', bar: '1h', same: true, split: false }, notes: NOTES, ...over,
})

/** The same trade five days in: one day measured, two to come. */
export const exitInWindow = (): ExitReview => {
  const x = exitReview()
  return { ...x, verdict: verdictOf('soon'), over: false, asOf: JOURNAL_NOW, days: [x.days[0], ...x.days.slice(1).map((d) => ({ ...d, status: 'later' as const, price: null, movePct: null, usd: null, held: 'unknown' as const }))] }
}

const TURN = ['early', 'stock', 'right', 'leverage', 'stock', 'close', 'right'] as const
const KEYS = ['2x-5x', '11x-20x', '2x-5x'] as const

/** The summary over trades: the ones of the last 28 days are too soon, the others take turns. */
export function exitSummary(trades: JournalTrade[], over: Partial<ExitSummary> = {}): ExitSummary {
  const closed = trades.filter((t) => t.status === 'closed')
  const old = closed.filter((t) => Date.parse(JOURNAL_NOW) - Date.parse(t.closedAt!) > 28 * DAY)
  const judged = old.map((t, i) => ({ t, id: TURN[i % TURN.length], key: KEYS[i % KEYS.length] }))
  const early = judged.length < 20
  return {
    account: trades[0]?.account ?? 'paper', closed: closed.length, judged: judged.length, early, need: 20, soon: closed.length - old.length, unknown: 0, pending: 0, older: 0,
    verdicts: early ? [] : (['stock', 'leverage', 'early', 'right', 'close'] as const).map((id) => {
      const mine = judged.filter((j) => j.id === id)
      return { id, trades: mine.length, share: winRange(mine.length, judged.length), ids: mine.slice(0, 5).map((j) => j.t.id) }
    }),
    leverage: [...new Set(judged.map((j) => j.key))].map((key) => {
      const mine = judged.filter((j) => j.key === key)
      const few = mine.length < 20
      return { key, trades: mine.length, early: few, verdicts: few ? null : Object.fromEntries(TURN.map((id) => [id, mine.filter((j) => j.id === id).length]).filter(([, count]) => count)) }
    }),
    recent: judged.slice(0, 5).map(({ t, id }) => ({ id: t.id, symbol: t.symbol, side: t.side, closedAt: t.closedAt!, leverage: 5, verdict: verdictOf(id) })),
    ...over,
  }
}
