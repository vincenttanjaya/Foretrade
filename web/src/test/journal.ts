// The trading journal's fixtures, shared by the page tests and the Playwright mock: round trips at fixed times, and the
// figures measured from them the way the API does (a plain normal range stands in for its bootstrap).
import { calibrationOf } from './sure'
import type { Counts, Day, Group, JournalFill, JournalTrade, Note, Pattern, Range, Review, Stats, Summary, Week } from '../lib/journal'

/** Friday 2026-12-18, noon UTC: the browser's clock in the journal's tests. */
export const JOURNAL_NOW = '2026-12-18T12:00:00Z'
export const SETUPS = ['Good business, cheap price', 'Pullback in an uptrend', 'Breakout', 'Range bounce', 'News or earnings', 'Fading a spike']
const HOUR = 3_600_000
const iso = (ms: number) => new Date(ms).toISOString()

export const note = (over: Partial<Note> = {}): Note => ({
  setup: '', planStop: null, planTarget: null, planStopLate: false, invalidation: '', feeling: '', mistakes: [], rating: '', text: '', skipped: false, updatedAt: JOURNAL_NOW, ...over,
})

export function journalTrade(over: Partial<JournalTrade> = {}): JournalTrade {
  const t: JournalTrade = {
    id: 'p_11111111-0000-4000-8000-000000000001', account: 'paper', venue: '', beforeReset: false, symbol: 'ETH', side: 'long', status: 'closed',
    openedAt: '2026-12-15T09:00:00Z', closedAt: '2026-12-15T15:00:00Z', holdSec: 6 * 3600, qty: 2, openQty: 0, entry: 4000, exit: 4060, notional: 8000,
    gross: 120, fees: 16, funding: -2, pnl: 102, pnlPct: 1.275, fills: 2, adds: 0, reduces: 0, leverage: null, stop: 3960, stopFrom: 'order', stopsKnown: true,
    target: 4100, riskUsd: 80, r: 1.275, stopMoves: { closer: 0, further: 0, removed: 0 }, source: 'manual', exitSource: 'manual', flags: [], note: null, partial: false, feesMissing: false, fundingMissing: false, sure: null, sureUntil: null,
    excursion: { status: 'measured', reason: '', bar: '15m', best: 4080, worst: 3980, bestPct: 2, worstPct: -0.5, bestR: 2, worstR: -0.5, keptPct: 75 }, ...over,
  }
  return t
}

export const fillsOf = (t: JournalTrade): JournalFill[] => {
  const [buy, sell] = t.side === 'long' ? (['buy', 'sell'] as const) : (['sell', 'buy'] as const)
  const base = { fee: t.fees / 2, feeOther: '', stop: t.stop, target: t.target, note: '' }
  return [
    { ...base, id: `${t.id}-1`, side: buy, qty: t.qty, price: t.entry, at: t.openedAt, source: t.source },
    ...(t.closedAt && t.exit != null ? [{ ...base, id: `${t.id}-2`, side: sell, qty: t.qty, price: t.exit, at: t.closedAt, source: t.exitSource }] : []),
  ]
}

const MARKETS = [['ETH', 2985], ['BTC', 84_000], ['NVDA', 235], ['SOL', 200], ['TSLA', 369]] as const

/** `n` closed trades, one every 34 hours up to yesterday, newest first, then one still open on top. */
export function journalTrades(n: number): JournalTrade[] {
  let seed = 7
  const rnd = () => (seed = (seed * 16_807) % 2_147_483_647) / 2_147_483_647
  const last = Date.parse(JOURNAL_NOW) - 20 * HOUR
  const rows = Array.from({ length: n }, (_, i) => {
    const [symbol, price] = MARKETS[Math.floor(rnd() * MARKETS.length)]
    const side = rnd() < 0.72 ? 'long' : 'short'
    const win = rnd() < 0.55
    const pct = win ? 0.4 + rnd() * 2.6 : -(0.5 + rnd() * 2.2)
    const held = Math.round((win ? 1 + rnd() * 5 : 5 + rnd() * 20) * 3600)
    const closed = last - i * 34 * HOUR
    const notional = 2000 + Math.round(rnd() * 40) * 100
    const gross = (notional * pct) / 100
    const fees = notional * 0.002
    const pnl = gross - fees
    const stop = i % 4 !== 1
    const dir = side === 'long' ? 1 : -1
    const best = win ? pct * (1.1 + rnd()) : rnd() * 1.2
    const worst = win ? -rnd() : pct * (1 + rnd() * 0.2)
    const risk = notional * 0.015
    const flags = [...(stop ? [] : ['no_stop']), ...(!win && i % 5 === 0 ? ['after_loss'] : [])]
    return journalTrade({
      id: `p_11111111-0000-4000-8000-${String(n - i).padStart(12, '0')}`, symbol, side, openedAt: iso(closed - held * 1000), closedAt: iso(closed), holdSec: held,
      qty: notional / price, entry: price, exit: price * (1 + (dir * pct) / 100), notional, gross, fees, funding: 0, pnl, pnlPct: (pnl / notional) * 100,
      stop: stop ? price * (1 - dir * 0.015) : null, stopFrom: stop ? 'order' : '', target: null, riskUsd: stop ? risk : null, r: stop ? pnl / risk : null, source: i % 6 === 2 ? 'agent' : 'manual', flags,
      excursion: { status: 'measured', reason: '', bar: '15m', best: price * (1 + (dir * best) / 100), worst: price * (1 + (dir * worst) / 100), bestPct: best, worstPct: worst, bestR: stop ? best / 1.5 : null, worstR: stop ? worst / 1.5 : null, keptPct: (pct / best) * 100 },
      note: i % 3 === 0 ? null : note({ setup: SETUPS[Math.floor(rnd() * 3)], rating: rnd() < 0.6 ? 'good' : 'poor', feeling: rnd() < 0.6 ? 'calm' : 'fomo', mistakes: win ? [] : ['late_exit'] }),
    })
  })
  const opened = Date.parse(JOURNAL_NOW) - 3 * HOUR
  return [journalTrade({ id: 'p_22222222-0000-4000-8000-000000000001', status: 'open', openedAt: iso(opened), closedAt: null, exit: null, exitSource: '', openQty: 2, holdSec: 3 * 3600, gross: 0, fees: 8, funding: 0, pnl: -8, pnlPct: -0.1, r: null, fills: 1 }), ...rows]
}

const sum = (xs: number[]) => xs.reduce((a, x) => a + x, 0)
export function winRange(wins: number, n: number): Range {
  const [z, p] = [1.96, wins / n]
  const [mid, half, den] = [p + (z * z) / (2 * n), z * Math.sqrt((p * (1 - p)) / n + (z * z) / (4 * n * n)), 1 + (z * z) / n]
  return { value: p * 100, low: ((mid - half) / den) * 100, high: ((mid + half) / den) * 100, n }
}
export function meanRange(xs: number[]): Range {
  const value = sum(xs) / xs.length
  const half = 1.96 * Math.sqrt(sum(xs.map((x) => (x - value) ** 2)) / Math.max(xs.length - 1, 1) / xs.length)
  return { value, low: xs.length < 5 ? null : value - half, high: xs.length < 5 ? null : value + half, n: xs.length }
}

export function summaryOf(trades: JournalTrade[]): Summary {
  const ts = trades.filter((t) => t.status === 'closed').sort((a, b) => a.closedAt!.localeCompare(b.closedAt!))
  const pnls = ts.map((t) => t.pnl)
  const [won, lost, rs] = [pnls.filter((p) => p > 0), pnls.filter((p) => p < 0), ts.flatMap((t) => (t.r == null ? [] : [t.r]))]
  const [pnl, fees, funding, grossProfit] = [sum(pnls), sum(ts.map((t) => t.fees)), sum(ts.map((t) => t.funding)), sum(ts.map((t) => Math.max(t.gross, 0)))]
  const byPnl = [...ts].sort((a, b) => b.pnl - a.pnl)
  const mark = (t?: JournalTrade) => (t ? { id: t.id, symbol: t.symbol, pnl: t.pnl } : null)
  let [total, peak, usd, from, to] = [0, 0, 0, '', '']
  let peakAt = ts[0]?.openedAt ?? ''
  for (const t of ts) {
    total += t.pnl
    if (total >= peak) [peak, peakAt] = [total, t.closedAt!]
    else if (peak - total > usd) [usd, from, to] = [peak - total, peakAt, t.closedAt!]
  }
  return {
    trades: ts.length, early: ts.length < 20, wins: won.length, losses: lost.length, winRate: ts.length ? winRange(won.length, ts.length) : null, pnl,
    avgWin: won.length ? sum(won) / won.length : null, avgLoss: lost.length ? sum(lost) / lost.length : null,
    expectancy: ts.length ? meanRange(pnls) : null, expectancyR: rs.length ? meanRange(rs) : null, profitFactor: lost.length ? sum(won) / -sum(lost) : null,
    drawdown: usd ? { usd, from, to, recovered: peakAt > to } : null, fees, funding, grossProfit,
    feesPct: grossProfit ? (fees / grossProfit) * 100 : null, fundingPct: grossProfit ? (-funding / grossProfit) * 100 : null,
    best: won.length ? mark(byPnl[0]) : null, worst: lost.length ? mark(byPnl.at(-1)) : null, pnlWithoutBest: won.length ? pnl - byPnl[0].pnl : null,
  }
}

const BY: Record<string, (t: JournalTrade) => string> = {
  setup: (t) => t.note?.setup || 'none',
  symbol: (t) => t.symbol,
  side: (t) => t.side,
  source: (t) => ({ manual: 'hand', agent: 'ai' })[t.source] ?? 'exchange',
  rating: (t) => t.note?.rating || 'none',
  feeling: (t) => t.note?.feeling || 'none',
  mistake: (t) => t.note?.mistakes[0] || 'none',
  weekday: (t) => new Date(t.openedAt).toLocaleDateString('en-US', { weekday: 'long' }),
  hour: (t) => String(new Date(t.openedAt).getHours()),
  hold: (t) => (t.holdSec < 4 * 3600 ? '1h-4h' : t.holdSec < 86_400 ? '4h-1d' : '1d-3d'),
  leverage: () => 'none',
  exit: () => 'hand',
}
function grouped(ts: JournalTrade[], key: (t: JournalTrade) => string) {
  const out = new Map<string, JournalTrade[]>()
  for (const t of ts) out.set(key(t), [...(out.get(key(t)) ?? []), t])
  return out
}
export function groupsOf(closed: JournalTrade[]): Group[] {
  return Object.entries(BY).map(([by, key]) => ({
    by,
    rows: [...grouped(closed, key)].map(([k, ts]) => {
      const rs = ts.flatMap((t) => (t.r == null ? [] : [t.r]))
      return { key: k, trades: ts.length, early: ts.length < 20, winRate: winRange(ts.filter((t) => t.pnl > 0).length, ts.length), pnl: sum(ts.map((t) => t.pnl)), expectancy: meanRange(ts.map((t) => t.pnl)), avgR: rs.length ? sum(rs) / rs.length : null, rTrades: rs.length }
    }).sort((a, b) => b.trades - a.trades),
  }))
}

export function patternsOf(closed: JournalTrade[]): Pattern[] {
  const early = closed.length < 20
  const ids = closed.slice(0, 5).map((t) => t.id)
  const p = (over: Partial<Pattern>): Pattern => ({ id: 'no_stop', verdict: 'early', tone: 'neutral', title: '', evidence: [], trades: ids, n: closed.length, ...over })
  return [
    p({ id: 'size_after_loss', title: early ? 'Size after a loss' : 'No clear change in size after a loss', verdict: early ? 'early' : 'unclear', evidence: early ? ['Needs 10 trades of each kind. So far 3 trades opened after a loss and 4 after a win.'] : ['After a loss your middle-sized position was $4,100 (15 trades). After a win it was $3,900 (18 trades).', 'That is 1.1 times the size. The sample leaves room for anything from 0.8 to 1.4 times.'] }),
    p({ id: 'quick_reentry', title: 'Trades straight after a loss', evidence: [`3 of your ${closed.length} trades opened within 30 minutes of a losing close.`, 'Comparing how they went needs 10 of them and 10 others.'] }),
    early
      ? p({ id: 'cut_winners', title: 'Winners and losers: how long you hold', evidence: ['Needs 10 winners and 10 losers. So far there are 4 and 4.'] })
      : p({ id: 'cut_winners', verdict: 'clear', tone: 'bad', title: 'You hold losers longer than winners', evidence: ['Half of your losers were held longer than 14h 5m (15 trades), half of your winners longer than 3h 20m (19 trades).', 'Losers are held 4.2 times as long. The sample leaves room for anything from 2.6 to 5.8 times.', 'Winners were closed with 68% of their best move kept, in the middle of 19 trades with candles.'] }),
    p({ id: 'moved_stops', verdict: early ? 'early' : 'clear', tone: early ? 'neutral' : 'good', title: early ? 'Stops moved away from the price' : 'You leave your stops alone', trades: [], evidence: ['0 of 25 trades with a stop had it moved further away or removed while open.'] }),
    p({ id: 'no_stop', title: 'Trades without a stop', verdict: early ? 'early' : 'unclear', evidence: ['9 of 34 trades never had a stop.', 'As a share that is 26%. The sample leaves room for 15% to 43%.'] }),
  ]
}

const localDate = (t: string) => new Date(t).toLocaleDateString('en-CA')
export function statsOf(trades: JournalTrade[], counts: Counts, over: Partial<Stats> = {}): Stats {
  const closed = trades.filter((t) => t.status === 'closed')
  const daily: Day[] = [...grouped(closed, (t) => localDate(t.closedAt!))]
    .map(([date, ts]) => ({ date, pnl: sum(ts.map((t) => t.pnl)), trades: ts.length, wins: ts.filter((t) => t.pnl > 0).length }))
    .sort((a, b) => a.date.localeCompare(b.date))
  return {
    ...summaryOf(closed), account: trades[0]?.account ?? 'paper', zone: 'UTC', open: trades.filter((t) => t.status === 'open').length, cutByReset: trades.filter((t) => t.status === 'reset').length,
    beforeReset: closed.filter((t) => t.beforeReset).length, skipped: 0, partial: trades.filter((t) => t.status === 'partial').length, feesMissing: closed.filter((t) => t.feesMissing).length, fundingMissing: closed.filter((t) => t.fundingMissing).length, unverified: 0, accounts: [], groups: groupsOf(closed), patterns: patternsOf(closed), daily, counts, measuring: 0, sure: calibrationOf(trades), ...over,
  }
}
export const countsOf = (paper: JournalTrade[], real: JournalTrade[] = []): Counts => {
  const n = (ts: JournalTrade[]) => ({ closed: ts.filter((t) => t.status === 'closed').length, open: ts.filter((t) => t.status === 'open').length })
  return { paper: n(paper), real: n(real) }
}

export function weekOf(trades: JournalTrade[], start: string, reviews: Review[] = []): Week {
  const at = (weeks: number) => new Date(`${start}T00:00:00`).getTime() + weeks * 7 * 24 * HOUR
  const within = (a: number, b: number) => trades.filter((t) => t.status === 'closed' && Date.parse(t.closedAt!) >= a && Date.parse(t.closedAt!) < b)
  const week = within(at(0), at(1))
  const all = within(0, at(1))
  return {
    account: trades[0]?.account ?? 'paper', start, zone: 'UTC', over: at(1) <= Date.parse(JOURNAL_NOW), summary: summaryOf(week), previous: summaryOf(within(at(-1), at(0))), all: summaryOf(all),
    trades: week, unrated: week.filter((t) => !t.note?.rating).length, patterns: patternsOf(all), reviews: reviews.filter((r) => r.weekStart === start), measuring: 0,
  }
}

export function reviewOf(week: Week, over: Partial<Review> = {}): Review {
  const ids = week.trades.map((t) => t.id)
  return {
    id: '33333333-0000-4000-8000-000000000001', account: week.account, weekStart: week.start, zone: week.zone, status: 'completed', error: '', trades: week.summary.trades, pnl: week.summary.pnl,
    createdAt: JOURNAL_NOW, completedAt: JOURNAL_NOW,
    review: {
      headline: 'A week of patient entries, and one loser you kept too long.',
      points: [
        { kind: 'good', text: 'You set a stop with the order on most trades, so one bad day stayed small.', trades: ids.slice(0, 2) },
        { kind: 'bad', text: 'You held the losing trade well past the point where your own note said you were wrong.', trades: ids.slice(-1) },
      ],
      keep: { text: 'Keep setting the stop together with the order.', trades: ids.slice(0, 1) },
      change: { text: 'When a trade passes the price that proves you wrong, close it the same hour.', trades: ids.slice(-1) },
      summary: week.summary,
    },
    ...over,
  }
}
