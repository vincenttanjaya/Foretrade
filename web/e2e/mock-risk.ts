// The risk page's routes for the mock API (contract "Risk of everything together"). A handful of past days with a move
// per kind of asset are played on what the session holds; the bets, the room and the cuts follow from them as in the API.
import type { LiveAccount } from '../src/lib/live'
import type { RiskBook, RiskCompared, RiskGroup, RiskPast, RiskPosition, RiskSide, RiskSummary, RiskTrial } from '../src/lib/risk'
import type { Portfolio } from '../src/lib/types'

type On = (method: string, path: string, handler: (c: { s: any; q: URLSearchParams }) => unknown) => void
type Held = { symbol: string; name: string; value: number; own: number | null } // own: an isolated position's money
type Account = { id: string; account: 'paper' | 'real'; label: string; liquidates: boolean; estimated: boolean; syncedAt: string | null; equity: number | null; held: Held[]; unpriced: string[]; problem?: string }
type Mark = { symbol: string; name: string; price: number }

const CHIPS = ['NVDA', 'AMD', 'TSM', 'SMSN', 'SKHX', 'AVGO', 'MU', 'INTC', 'ASML']
const COINS = ['BTC', 'ETH', 'SOL', 'BNB', 'XRP', 'DOGE', 'ADA', 'AVAX', 'LINK', 'HYPE']
const NEW = ['CRWV'] // too few days of history
const groupOf = (symbol: string): RiskGroup => (CHIPS.includes(symbol) ? 'chips' : COINS.includes(symbol) ? 'coins' : ['PAXG', 'GOLD', 'SILVER', 'WTI'].includes(symbol) ? 'other' : 'stocks')
const RATE = 0.03032 // the maintenance rate with the fee

type Moves = Partial<Record<RiskGroup, number>>
type Day = { kind: RiskPast['kind']; from: string; to: string; weekend?: boolean; moves: Moves }
const DAYS: Day[] = [
  { kind: 'day', from: '2020-03-16', to: '2020-03-16', moves: { chips: -17.2, stocks: -11.8, coins: -8.1, other: -2.4 } },
  { kind: 'day', from: '2025-01-27', to: '2025-01-27', moves: { chips: -15.1, stocks: 0.6, coins: -4.2, other: -0.7 } },
  { kind: 'day', from: '2025-04-04', to: '2025-04-04', moves: { chips: -8.9, stocks: -6.1, coins: -1.3, other: -2.6 } },
  { kind: 'day', from: '2022-06-13', to: '2022-06-13', moves: { chips: -6.2, stocks: -4.4, coins: -15.9, other: -1.9 } },
  { kind: 'day', from: '2024-08-02', to: '2024-08-02', moves: { chips: -5.7, stocks: -2.2, coins: -6.4, other: 0.2 } },
  { kind: 'day', from: '2025-04-09', to: '2025-04-09', moves: { chips: 17.8, stocks: 10.1, coins: 8.2, other: 3.1 } },
  { kind: 'week', from: '2020-03-09', to: '2020-03-15', moves: { chips: -14.8, stocks: -11.1, coins: -38.4, other: -8.6 } },
  { kind: 'week', from: '2025-03-30', to: '2025-04-05', moves: { chips: -19.4, stocks: -9.6, coins: -2.8, other: -1.4 } },
  { kind: 'gap', from: '2024-08-03', to: '2024-08-04', weekend: true, moves: { chips: -7.9, stocks: -4.8, coins: -10.2, other: 0 } },
  { kind: 'gap', from: '2025-01-26', to: '2025-01-27', moves: { chips: -11.6, stocks: -0.4 } },
]
/** A little of its own for each symbol, so that no two rows are equal. */
const own = (symbol: string) => 0.9 + ([...symbol].reduce((n, c) => n + c.charCodeAt(0), 0) % 21) / 100

function play(a: Account, day: Day): RiskPast {
  const seen = a.held.filter((h) => !NEW.includes(h.symbol))
  const moves = seen
    .filter((h) => day.moves[groupOf(h.symbol)] != null)
    .map((h) => ({ symbol: h.symbol, value: h.value, own: h.own, movePct: day.moves[groupOf(h.symbol)]! * (day.kind === 'shock' ? 1 : own(h.symbol)) }))
    .map((m) => ({ ...m, pnl: (m.value * m.movePct) / 100 }))
    .sort((x, y) => x.pnl - y.pnl)
  const pnl = moves.reduce((n, m) => n + m.pnl, 0)
  const lost = moves.filter((m) => m.own != null && m.own + m.pnl <= Math.abs(m.value) * (1 + m.movePct / 100) * RATE)
  const shared = moves.filter((m) => m.own == null)
  const asked = shared.reduce((n, m) => n + Math.abs(m.value) * (1 + m.movePct / 100) * RATE, 0)
  const left = a.equity == null ? null : a.equity + shared.reduce((n, m) => n + m.pnl, 0)
  const short = left == null || !shared.length ? 0 : Math.max(asked - left, 0)
  const need = short + lost.reduce((n, m) => n + Math.abs(m.value) * (1 + m.movePct / 100) * RATE - m.own! - m.pnl, 0)
  const fate = !a.liquidates ? 'none' : need > 0 ? 'liquidated' : left == null && shared.length > 0 ? 'unknown' : left != null && left < asked * 2 ? 'maybe' : 'kept'
  return {
    kind: day.kind, from: day.from, to: day.to, weekend: day.weekend === true, pnl, equityPct: a.equity ? (pnl / a.equity) * 100 : null,
    fate, on: fate === 'liquidated' ? day.to : '', lost: lost.map((m) => m.symbol), need: fate === 'none' ? 0 : need, needLow: fate === 'maybe' ? asked : need,
    moves: moves.map(({ symbol, movePct, pnl }) => ({ symbol, movePct, pnl })), missing: [], missingPct: 0,
  }
}

function summary(a: Account): RiskSummary {
  const seen = a.held.filter((h) => !NEW.includes(h.symbol))
  const gross = a.held.reduce((n, h) => n + Math.abs(h.value), 0)
  const net = a.held.reduce((n, h) => n + h.value, 0)
  const all = seen.length ? DAYS.map((d) => play(a, d)) : []
  const worst = (kind: string) => all.filter((p) => p.kind === kind && p.pnl < 0).sort((x, y) => x.pnl - y.pnl)
  const days = all.filter((p) => p.kind === 'day')
  const known = !a.liquidates || (a.equity != null && a.held.length > 0) || (a.unpriced.length === 0 && a.held.every((h) => h.own != null))
  const maintenance = gross * RATE
  const groups = [...new Set(seen.map((h) => groupOf(h.symbol)))]
  const size = seen.reduce((n, h) => n + Math.abs(h.value), 0)
  const part = (g: RiskGroup) => seen.filter((h) => groupOf(h.symbol) === g).reduce((n, h) => n + Math.abs(h.value), 0) / size
  const risk = (g: RiskGroup) => part(g) ** 2 / groups.reduce((n, x) => n + part(x) ** 2, 0)
  return {
    gross, net, equity: a.equity,
    past: {
      days: seen.length ? 2513 : 0, from: seen.length ? '2016-10-06' : '', to: seen.length ? '2026-10-05' : '',
      liquidated: days.filter((p) => p.fate === 'liquidated').length, maybe: days.filter((p) => p.fate === 'maybe').length, need: Math.max(0, ...days.map((p) => p.need)),
      worstDays: worst('day').slice(0, 5), worstWeeks: worst('week').slice(0, 3), worstGaps: worst('gap').slice(0, 3),
    },
    roomPct: known && a.liquidates && gross > 0 && a.equity != null && a.equity < gross ? Math.max(((a.equity - maintenance) / (gross - maintenance)) * 100, 0) : null, roomOf: '', roomKnown: known,
    bets: seen.length
      ? {
          effective: 1 / groups.reduce((n, g) => n + risk(g) ** 2, 0), positions: seen.length, days: 519, usualDay: size * 0.021,
          clusters: groups.map((g) => ({ g, symbols: seen.filter((h) => groupOf(h.symbol) === g).map((h) => h.symbol) })).filter((c) => c.symbols.length > 1)
            .map((c) => ({ symbols: c.symbols, riskPct: risk(c.g) * 100, exposurePct: part(c.g) * 100, rho: 0.78 })),
          hedges: [],
        }
      : null,
    market: seen.length ? { usd: net * 1.4, corr: 0.71, days: 519 } : null,
  }
}

function bookOf(a: Account): RiskBook {
  const s = summary(a)
  const seen = a.held.filter((h) => !NEW.includes(h.symbol))
  const rows: RiskPosition[] = [...a.held].sort((x, y) => Math.abs(y.value) - Math.abs(x.value)).map((h) => {
    const group = groupOf(h.symbol)
    const cluster = s.bets?.clusters.find((c) => c.symbols.includes(h.symbol))
    const mine = seen.filter((x) => groupOf(x.symbol) === group).reduce((n, x) => n + Math.abs(x.value), 0)
    const short = NEW.includes(h.symbol)
    const alone = s.bets ? 100 - s.bets.clusters.reduce((n, c) => n + c.riskPct, 0) : 0
    const singles = seen.filter((x) => !s.bets?.clusters.some((c) => c.symbols.includes(x.symbol))).reduce((n, x) => n + Math.abs(x.value), 0)
    return {
      symbol: h.symbol, name: h.name, known: true, side: h.value < 0 ? 'short' : 'long', value: h.value, isolated: h.own != null, group, sharePct: (Math.abs(h.value) / s.gross) * 100,
      riskPct: short ? null : cluster ? (cluster.riskPct * Math.abs(h.value)) / mine : (alone * Math.abs(h.value)) / singles,
      source: short ? '' : 'Yahoo Finance', from: short ? '2026-07-01' : '2016-10-06', sessions: short ? 66 : 2513, estimated: !short && group !== 'coins', leftOut: short ? 'short' : '',
    }
  })
  for (const symbol of a.unpriced)
    rows.push({ symbol, name: symbol, known: false, side: 'long', value: null, isolated: false, group: 'stocks', sharePct: null, riskPct: null, source: '', from: '', sessions: 0, estimated: false, leftOut: 'unpriced' })
  const now = s.past.worstDays[0]
  const cuts = !now || seen.length < 2 ? [] : seen.map((h) => {
    const then = summary({ ...a, held: a.held.map((x) => (x === h ? { ...x, value: x.value / 2 } : x)) }).past.worstDays[0]
    const close = Math.abs(h.value) / 2
    const saves = (then?.pnl ?? 0) - now.pnl
    return { symbol: h.symbol, close, saves, perDollar: saves / close, worst: then?.pnl ?? 0, worstOn: then?.from ?? '' }
  }).sort((x, y) => y.perDollar - x.perDollar)
  const usd = (x: number) => (x < 0 ? '−' : '') + '$' + Math.round(Math.abs(x)).toLocaleString('en-US')
  const answer: string[] = []
  if (s.bets && s.bets.positions > 1)
    answer.push([`${s.bets.positions} positions, about ${s.bets.effective.toFixed(1)} separate bets.`, ...s.bets.clusters.map((c) => `${c.symbols.join(', ')} move together: ${Math.round(c.riskPct)}% of your risk.`)].join(' '))
  if (now)
    answer.push(`The worst day since 6 Oct 2016 for what you hold now was 16 Mar 2020: it would have cost ${usd(-now.pnl)}${now.equityPct != null ? `, ${Math.round(-now.equityPct)}% of the account` : ''}.${now.fate === 'liquidated' ? ` It ends in a liquidation; ${usd(Math.ceil(now.need))} more collateral would have prevented it.` : ''}`)
  return {
    ...s, id: a.id, account: a.account, label: a.label, liquidates: a.liquidates, estimated: a.estimated, syncedAt: a.syncedAt, problem: a.problem ?? '', answer, positions: rows,
    leftOutPct: s.gross ? (a.held.filter((h) => NEW.includes(h.symbol)).reduce((n, h) => n + Math.abs(h.value), 0) / s.gross) * 100 : 0,
    cut: cuts[0]?.saves > 0 ? cuts[0] : null, cuts,
    notes: rows.length ? ['The past is not a limit: a day worse than all of these can come.', 'A stock perp is played with the history of the stock itself: an estimate.'] : [],
  }
}

export function registerRisk(on: On, d: { paper: (s: any) => Portfolio; real: (s: object) => LiveAccount[]; tradable: Mark[]; refuse: (status: number, code: string, message: string) => Error }) {
  const bad = (message: string) => d.refuse(400, 'bad_request', message)
  const accounts = (s: any): Account[] => {
    const p = d.paper(s)
    const unread = p.positions.filter((x) => x.marketValue == null).map((x) => x.symbol) // its prices can't be read
    const name = (symbol: string) => d.tradable.find((t) => t.symbol === symbol)?.name ?? symbol
    return [
      { id: 'paper', account: 'paper', label: 'Paper account', liquidates: p.mode === 'perp', estimated: false, syncedAt: null, equity: unread.length ? null : p.equity, unpriced: unread,
        problem: unread.length ? "Live prices can't be read right now. What this account is worth and what a fall would do to it are unknown until they are back." : '',
        held: p.positions.filter((x) => x.marketValue != null).map((x) => ({ symbol: x.symbol, name: name(x.symbol), value: x.marketValue, own: null })) },
      ...d.real(s).map((a): Account => ({
        id: a.id, account: 'real', label: a.label, liquidates: true, estimated: a.estimated, syncedAt: a.syncedAt, equity: a.equity,
        unpriced: a.positions.filter((x) => x.mark == null || !x.known).map((x) => x.symbol),
        held: a.positions.filter((x) => x.mark != null && x.known).map((x) => ({ symbol: x.symbol, name: name(x.symbol), value: x.mark! * x.qty * (x.side === 'long' ? 1 : -1), own: x.marginMode === 'isolated' ? x.margin : null })),
      })),
    ]
  }
  on('GET', '/api/risk', ({ s }) => ({ at: new Date().toISOString(), books: accounts(s).map(bookOf) }))
  on('GET', '/api/risk/what-if', ({ s, q }): RiskTrial => {
    const a = accounts(s).find((x) => x.id === (q.get('book') || 'paper'))
    if (!a) throw d.refuse(404, 'not_found', 'Not found.')
    const moves: Moves = {}
    for (const g of ['chips', 'stocks', 'coins', 'other'] as const) {
      const v = q.get(g)
      if (v == null) continue
      if (!(Number(v) >= -90 && Number(v) <= 100)) throw bad(`${g} must be from -90 to 100.`)
      moves[g] = Number(v)
    }
    const symbol = q.get('symbol') ?? ''
    if (!symbol && !Object.keys(moves).length) throw bad('Give a move or a trade.')
    const compared = (x: Account): RiskCompared => ({
      ...summary(x), leftOut: x.held.filter((h) => NEW.includes(h.symbol)).map((h) => h.symbol), shock: Object.keys(moves).length ? play(x, { kind: 'shock', from: '', to: '', moves }) : null,
    })
    const out: RiskTrial = { book: a.id, account: a.account, before: compared(a), after: null }
    if (symbol) {
      const asset = d.tradable.find((t) => t.symbol === symbol)
      if (!asset) throw bad('Unknown symbol.')
      const size = Number(q.get('size'))
      if (!(size >= 1 && size <= 1e8)) throw bad('size must be from 1 to 100000000.')
      const side: RiskSide = q.get('side') === 'short' ? 'short' : 'long'
      const leverage = Math.min(Number(q.get('leverage') ?? 20), 20)
      const fee = size * 0.00032
      const value = side === 'long' ? size : -size
      const held = a.held.some((h) => h.symbol === symbol) ? a.held.map((h) => (h.symbol === symbol ? { ...h, value: h.value + value } : h)) : [...a.held, { symbol, name: asset.name, value, own: null }]
      const used = a.held.reduce((n, h) => n + Math.abs(h.value) / 20, 0)
      out.after = {
        ...compared({ ...a, equity: a.equity == null ? null : a.equity - fee, held: held.filter((h) => Math.abs(h.value) > 1e-9) }),
        trade: { symbol, side, size, leverage, fee, fits: a.equity == null ? null : a.liquidates ? size / leverage <= a.equity - used : size <= a.equity },
      }
    }
    return out
  })
}
