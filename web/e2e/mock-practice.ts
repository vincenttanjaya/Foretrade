// Practice on past charts for the mock API (contract "Practice"): one invented stretch, played with the client's own
// margin sums. Step 3 is a wide bar that touches a stop and a target 5% away; step 6 opens 8% lower.
import type { Done, FillKind, PracticeCandle, PracticeResult, PracticeStats, Round, Side } from '../src/lib/practice'
import { quote } from '../src/lib/practiceQuote'

type Ctx = { s: object; body: any; q: URLSearchParams; id: string }
type On = (method: string, path: string, handler: (c: Ctx) => unknown, status?: number) => unknown
type Fail = (status: number, code: string, message: string) => Error

const START = 99
const round2 = (x: number) => Math.round(x * 100) / 100
const terms = { venue: 'PopDEX', asOf: '2026-12-24', maxLeverage: 20, feeRate: 0.00032, slippage: 0.0002, fundingPct: 0.01, minOrderUsd: 10,
  tiers: [{ upTo: 200_000, maxLeverage: 20, maintenanceRate: 0.03 }, { upTo: 1_000_000, maxLeverage: 10, maintenanceRate: 0.05 }] }

/** Weekday bars that end at 100 on day 0, then the round. */
function stretch(bars: number): PracticeCandle[] {
  const wave = (i: number) => 100 + 6 * Math.sin((i - START) / 9) + 2 * Math.sin((i - START) / 2.7)
  const out: PracticeCandle[] = []
  for (let i = 0; i <= START + bars; i++) {
    const [o, c] = [wave(i - 1), wave(i)]
    const wide = i === START + 3 ? 10 : 0.8
    const drop = i >= START + 6 ? 0.92 : 1
    const n = i - START
    out.push({ day: n + 2 * Math.floor((n + 2) / 5), o: round2(o * (i === START ? 1 : drop)), h: round2((Math.max(o, c) + wide) * drop), l: round2((Math.min(o, c) - wide) * drop), c: round2(c * drop) })
  }
  return out
}

type Game = { r: Round; all: PracticeCandle[]; cash: number; stopFirst: boolean; curve: number[]; trades: PracticeResult['trades'] }
type Mine = { game: Game | null; done: Round[] }
const owners = new WeakMap<object, Mine>()
const mine = (s: object): Mine => {
  let m = owners.get(s)
  if (!m) owners.set(s, (m = { game: null, done: [] }))
  return m
}

const last = (g: Game) => g.r.candles[g.r.candles.length - 1].c
function settle(g: Game) {
  const { r } = g
  const p = r.position
  const pnl = p ? (p.side === 'long' ? 1 : -1) * p.qty * (last(g) - p.entry) : 0
  const equity = g.cash + pnl
  if (p) Object.assign(p, { value: round2(p.qty * last(g)), pnl: round2(pnl), pnlPct: round2((pnl / equity) * 100) })
  r.account = { equity: round2(equity), returnPct: round2((equity / r.startUsd - 1) * 100), freeMargin: round2(equity - (p?.margin ?? 0)), worstPct: Math.max(r.account?.worstPct ?? 0, round2((1 - equity / Math.max(...g.curve, r.startUsd)) * 100)),
    fees: round2(r.fills.reduce((n, f) => n + f.fee, 0)), funding: 0, liquidations: r.fills.filter((f) => f.kind === 'liquidation').length }
}

function exit(g: Game, level: number, kind: FillKind) {
  const p = g.r.position!
  const d = p.side === 'long' ? 1 : -1
  const px = level * (1 - d * terms.slippage)
  const fee = p.qty * px * terms.feeRate
  const pnl = d * p.qty * (px - p.entry) - fee
  g.cash += pnl
  const bar = START + g.r.bar
  g.r.fills.push({ bar, side: d > 0 ? 'sell' : 'buy', kind, price: round2(px), usd: round2(p.qty * px), fee: round2(fee), pnl: round2(pnl) })
  g.trades.push({ side: p.side, leverage: p.leverage, openBar: p.openBar, closeBar: bar, entry: round2(p.entry), exit: round2(px), adds: 0, pnl: round2(pnl), pnlPct: round2((pnl / g.r.startUsd) * 100), end: kind, stopFirst: g.stopFirst, further: 0, riskPct: p.riskPct })
  g.r.position = null
}

function next(g: Game) {
  const { r } = g
  const c = g.all[START + ++r.bar]
  r.candles.push(c)
  const p = r.position
  if (p) {
    const d = p.side === 'long' ? 1 : -1
    const worst = d > 0 ? c.l : c.h
    const best = d > 0 ? c.h : c.l
    // The stop before the target, and the open where the bar opened beyond it.
    if (p.stop != null && d * (worst - p.stop) <= 0) exit(g, d * (c.o - p.stop) < 0 ? c.o : p.stop, 'stop')
    else if (p.liquidation != null && d * (worst - p.liquidation) <= 0) exit(g, p.liquidation, 'liquidation')
    else if (p.target != null && d * (best - p.target) >= 0) exit(g, d * (c.o - p.target) > 0 ? c.o : p.target, 'target')
  }
  settle(g)
  g.curve.push(r.account!.equity)
}

function finish(g: Game): Round {
  const { r } = g
  if (r.position) {
    exit(g, last(g), 'end')
    settle(g)
    g.curve[g.curve.length - 1] = r.account!.equity
  }
  const holdCurve = r.candles.slice(START).map((c) => round2((r.startUsd * c.c) / g.all[START].c))
  const hold = round2((holdCurve[holdCurve.length - 1] / r.startUsd - 1) * 100)
  const bare = g.trades.some((t) => !t.stopFirst)
  const most = Math.max(0, ...g.trades.map((t) => t.riskPct))
  const result: PracticeResult = {
    endUsd: r.account!.equity, returnPct: r.account!.returnPct, holdPct: hold, onePct: round2(r.account!.returnPct / 3), worstPct: r.account!.worstPct, holdWorstPct: 9.6, oneWorstPct: round2(r.account!.worstPct / 3),
    fees: r.account!.fees, funding: 0, liquidations: r.account!.liquidations, early: r.bar < r.bars, trades: g.trades, fills: r.fills, curve: g.curve, holdCurve,
    discipline: !g.trades.length ? null : { held: !bare, checks: [
      { key: 'stop', ok: !bare, text: bare ? 'The trade started without a stop.' : 'Every trade had its stop before it started.' },
      { key: 'moved', ok: true, text: 'No stop was moved further away or taken off.' },
      { key: 'risk', ok: null, text: `The most one trade put at risk was ${most}% of the account. You have no rule for that yet.` },
    ] },
  }
  const day = (n: number) => new Date(Date.parse('2014-03-03') + n * 86_400_000).toISOString().slice(0, 10)
  return { ...r, status: 'finished', first: 0, candles: g.all, account: null, position: null, result,
    reveal: { symbol: 'NVDA', name: 'NVIDIA', source: 'Yahoo Finance, NVDA', currency: 'USD', from: day(0), to: day(r.candles[r.candles.length - 1].day), factor: 5.4, tradable: true, ownListed: true, ownLeverage: 20 } }
}

function stats(done: Round[]): PracticeStats {
  const traded = done.filter((r) => r.result!.trades.length)
  const mean = (xs: number[]) => (xs.length ? { value: round2(xs.reduce((a, b) => a + b, 0) / xs.length), low: null, high: null, n: xs.length } : null)
  const of = (f: (x: PracticeResult) => number) => mean(traded.map((r) => f(r.result!)))
  const held = traded.filter((r) => r.result!.discipline!.held)
  return {
    rounds: done.length, traded: traded.length, early: true,
    won: traded.length ? { value: round2((traded.filter((r) => r.result!.returnPct > 0).length / traded.length) * 100), low: 3, high: 100, n: traded.length } : null,
    average: of((x) => x.returnPct), againstHold: of((x) => x.returnPct - x.holdPct), againstOne: of((x) => x.returnPct - x.onePct),
    worstPct: traded.length ? Math.max(...traded.map((r) => r.result!.worstPct)) : null, liquidated: traded.filter((r) => r.result!.liquidations).length, stoppedEarly: done.filter((r) => r.result!.early).length,
    disciplined: traded.length ? { held: held.length, broken: traded.length - held.length, avgHeld: mean(held.map((r) => r.result!.returnPct)), avgBroken: mean(traded.filter((r) => !held.includes(r)).map((r) => r.result!.returnPct)) } : null,
    notes: traded.length ? [`${traded.length === 1 ? '1 round with a trade' : `${traded.length} rounds with a trade`} so far: too few to tell skill from luck. From 20 on the ranges start to mean something.`,
      'Practice is kinder than trading: nothing real is at stake, and the stocks here are companies that still exist today.'] : [],
  }
}

const row = (r: Round): Done => ({ id: r.id, market: r.market, barSize: r.barSize, symbol: r.reveal!.symbol, name: r.reveal!.name, from: r.reveal!.from, to: r.reveal!.to, bars: r.bar, barsTotal: r.bars, returnPct: r.result!.returnPct,
  holdPct: r.result!.holdPct, onePct: r.result!.onePct, worstPct: r.result!.worstPct, trades: r.result!.trades.length, liquidations: r.result!.liquidations, disciplined: r.result!.discipline?.held ?? null, finishedAt: r.createdAt })

export function registerPractice(on: On, fail: Fail) {
  on('GET', '/api/practice', ({ s }) => ({ round: mine(s).game?.r ?? null, stats: stats(mine(s).done) }))
  on('GET', '/api/practice/rounds', ({ s }) => ({ rounds: mine(s).done.map(row), nextCursor: '' }))
  on('GET', '/api/practice/rounds/:id', ({ s, id }) => {
    const m = mine(s)
    const r = m.game?.r.id === id ? m.game.r : m.done.find((x) => x.id === id)
    if (!r) throw fail(404, 'not_found', 'Not found.')
    return { round: r }
  })
  on('POST', '/api/practice/rounds', ({ s, body }) => {
    const m = mine(s)
    if (m.game) throw fail(409, 'conflict', 'You are in a round already. Finish it first.')
    const all = stretch(body.bars)
    const r: Round = { id: crypto.randomUUID(), status: 'open', version: 1, market: body.market, barSize: body.barSize, scaled: !body.realPrices, start: START, bar: 0, bars: body.bars, first: 0, candles: all.slice(0, START + 1),
      startUsd: 10_000, riskRule: null, terms, account: null, position: null, fills: [], reveal: null, result: null, createdAt: new Date().toISOString() }
    m.game = { r, all, cash: r.startUsd, stopFirst: false, curve: [r.startUsd], trades: [] }
    settle(m.game)
    return { round: r }
  }, 201)
  on('POST', '/api/practice/rounds/:id/steps', ({ s, id, body }) => {
    const m = mine(s)
    const g = m.game
    if (!g || g.r.id !== id) throw fail(m.done.some((r) => r.id === id) ? 409 : 404, m.done.some((r) => r.id === id) ? 'stale_round' : 'not_found', 'Not found.')
    const { r } = g
    if (body.version !== r.version) throw fail(409, 'stale_round', 'This round has moved on, here or on another device.')
    if (body.action === 'next') next(g)
    else if (body.action === 'close') {
      if (!r.position) throw fail(400, 'bad_request', 'There is nothing to close.')
      exit(g, last(g), 'close')
    } else if (body.action === 'levels') Object.assign(r.position!, { stop: body.stop, target: body.target })
    else if (body.action === 'buy' || body.action === 'sell') {
      const side: Side = body.action === 'buy' ? 'long' : 'short'
      const q = quote(r, side, { leverage: body.leverage, size: body.riskPct ? { by: 'risk', pct: body.riskPct } : { by: 'margin', pct: body.marginPct }, stop: body.stop, target: body.target })
      if (q.problem) throw fail(400, 'bad_request', q.problem)
      const px = last(g) * (1 + (side === 'long' ? 1 : -1) * terms.slippage)
      const fee = q.usd * terms.feeRate
      const old = r.position
      const qty = q.usd / px
      g.cash -= fee
      if (!old) g.stopFirst = body.stop != null
      r.fills.push({ bar: START + r.bar, side: body.action, kind: old ? 'add' : 'open', price: round2(px), usd: round2(q.usd), fee: round2(fee), pnl: null })
      r.position = { side, qty: (old?.qty ?? 0) + qty, value: 0, entry: ((old?.qty ?? 0) * (old?.entry ?? 0) + qty * px) / ((old?.qty ?? 0) + qty), leverage: old?.leverage ?? body.leverage, margin: round2((old?.margin ?? 0) + q.margin), pnl: 0, pnlPct: 0,
        stop: body.stop, target: body.target, liquidation: q.liquidation, riskPct: round2((old?.riskPct ?? 0) + (q.lossPct ?? 100)), openBar: old?.openBar ?? START + r.bar }
    }
    r.version++
    settle(g)
    if (body.action === 'finish' || r.bar === r.bars) {
      const over = finish(g)
      m.done.unshift(over)
      m.game = null
      return { round: over }
    }
    // Only the newest bar, as the API answers.
    return { round: { ...r, first: r.candles.length - 1, candles: r.candles.slice(-1) } }
  })
}
