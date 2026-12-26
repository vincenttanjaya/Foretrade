// Strategy scans for the mock API (contract "Scan a strategy"). A scan reads a few more markets each time it is asked
// for, and one market of every full group cannot be read.
import { randomUUID } from 'node:crypto'
import type { ScanChance, ScanGroup, ScanRow, StrategyScan } from '../src/lib/scan'
import type { Strategy } from '../src/lib/types'

type Market = { symbol: string; name: string; price: number }
type Ctx<S> = { s: S; q: URLSearchParams; id: string; body: any }
type On<S> = (method: string, path: string, handler: (c: Ctx<S>) => unknown, status?: number) => void

const round = (x: number) => Math.round(x * 100) / 100
const ago = (days: number) => new Date(Date.now() - days * 86_400_000).toISOString()

function row(m: Market, i: number): ScanRow {
  const side = i % 5 === 0 ? 'long' : i % 7 === 3 ? 'short' : 'flat'
  const trades = i % 11 === 6 ? 0 : 6 + (i % 13)
  return {
    symbol: m.symbol, name: m.name, side, since: trades ? ago(1 + (i % 9)) : null, asOf: ago(0.05), price: m.price,
    movePct: side === 'flat' ? null : round(((i * 37) % 90) / 10 - 3),
    totalReturnPct: trades ? round(((i * 53) % 700) / 10 - 22) : 0, buyHoldReturnPct: round(((i * 29) % 600) / 10 - 14), maxDrawdownPct: 14.2,
    winRatePct: trades ? 45 : null, trades, shortSample: trades < 10, watching: false,
    betterThanPct: trades < 10 ? null : (i * 41) % 100,
  }
}

// What the best of so many markets shows at random dates; the best one of a full group goes beyond it.
function chance(rows: ScanRow[]): ScanChance | null {
  const judged = rows.filter((r) => r.trades >= 10).sort((a, b) => b.totalReturnPct - a.totalReturnPct)
  if (judged.length < 2) return null
  return { runs: 400, markets: judged.length, bestPct: 31.4, highPct: 44.9, topPct: judged[0].totalReturnPct, standOut: judged.length > 5 ? [judged[0].symbol] : [] }
}

const count = (rows: ScanRow[], side: ScanRow['side']) => rows.filter((r) => r.side === side).length
function read(rows: ScanRow[]) {
  const traded = rows.filter((r) => r.trades)
  const luck = chance(rows)
  return [
    `Of ${rows.length} markets, the rules are long on ${count(rows, 'long')}, short on ${count(rows, 'short')} and out of ${count(rows, 'flat')}.`,
    `Over their past they beat buying and holding on ${traded.filter((r) => r.totalReturnPct > r.buyHoldReturnPct).length} of the ${traded.length} they traded, with a short record on ${traded.filter((r) => r.shortSample).length}.`,
    ...(luck
      ? [
          `The best of ${luck.markets} markets always looks good. With the same trades at random dates the best one typically shows +${luck.bestPct}%; here it shows +${luck.topPct}%.`,
          luck.standOut.length ? `One stands out beyond that: ${rows.find((r) => r.symbol === luck.standOut[0])!.name}.` : 'None stands out beyond what luck gives over that many markets, so don\'t pick one for its past here. A real edge with few trades can go unseen too.',
        ]
      : [`With ${traded.length} markets tried, the best one can look good by luck alone: expect less from it than its past shows.`]),
  ]
}

/** `find` is the strategy the user may open, or throws 404. */
export function registerScan<S extends object>(
  on: On<S>,
  groups: Record<Exclude<ScanGroup, 'mine'>, Market[]>,
  find: (s: S, id: string) => Strategy,
  follows: (s: S, strategyId: string) => Set<string>, // symbols, '' for its own
  refuse: (status: number, code: string, message: string) => Error,
) {
  type Kept = { scan: StrategyScan; markets: Market[]; own: string }
  const kept = new WeakMap<S, Kept[]>() // newest first
  const of = (s: S) => kept.get(s) ?? kept.set(s, []).get(s)!
  const view = (s: S, k: Kept): StrategyScan => {
    const set = follows(s, k.scan.strategyId)
    const rank = { long: 0, short: 1, flat: 2 }
    const rows = k.scan.rows.map((r) => ({ ...r, watching: set.has(r.symbol === k.own ? '' : r.symbol) }))
    rows.sort((a, b) => rank[a.side] - rank[b.side] || (b.since ?? '').localeCompare(a.since ?? ''))
    const over = k.scan.status !== 'running'
    return { ...k.scan, rows, read: over ? read(rows) : [], chance: over ? chance(rows) : null }
  }
  const one = (s: S, id: string) => {
    const k = of(s).find((x) => x.scan.id === id)
    if (!k) throw refuse(404, 'not_found', 'Not found.')
    return k
  }

  on(
    'POST',
    '/api/strategy-scans',
    ({ s, body }) => {
      const group = body.group as ScanGroup
      if (!['us', 'asia', 'crypto', 'mine'].includes(group)) throw refuse(400, 'bad_request', 'group must be us, asia, crypto or mine.')
      const strategy = find(s, body.strategyId)
      if (of(s).some((k) => k.scan.status === 'running')) throw refuse(409, 'conflict', 'A scan is still running. Wait for it, or stop it first.')
      const markets = group === 'mine' ? groups.crypto.slice(0, 3) : groups[group]
      const scan: StrategyScan = { id: randomUUID(), strategyId: strategy.id, name: strategy.name, interval: strategy.spec.interval, group, status: 'running', total: markets.length, rows: [], failed: [], read: [], createdAt: new Date().toISOString(), finishedAt: null }
      const k = { scan, markets, own: strategy.spec.symbol }
      of(s).unshift(k)
      return { scan: view(s, k) }
    },
    202,
  )
  on('GET', '/api/strategy-scans', ({ s, q }) => {
    const k = of(s).find((x) => x.scan.strategyId === q.get('strategyId'))
    return { scan: k ? view(s, k) : null }
  })
  on('GET', '/api/strategy-scans/:id', ({ s, id }) => {
    const k = one(s, id)
    if (k.scan.status === 'running') {
      const from = k.scan.rows.length + k.scan.failed.length
      k.markets.slice(from, from + Math.ceil(k.markets.length / 2)).forEach((m, i) => {
        if (from + i === 1 && k.markets.length > 5) k.scan.failed.push({ symbol: m.symbol, reason: 'Its prices could not be read.' })
        else k.scan.rows.push(row(m, from + i))
      })
      if (k.scan.rows.length + k.scan.failed.length === k.scan.total) Object.assign(k.scan, { status: 'done', finishedAt: new Date().toISOString() })
    }
    return { scan: view(s, k) }
  })
  on(
    'DELETE',
    '/api/strategy-scans/:id',
    ({ s, id }) => {
      const k = of(s).find((x) => x.scan.id === id)
      if (k?.scan.status === 'running') Object.assign(k.scan, { status: 'stopped', finishedAt: new Date().toISOString() })
    },
    204,
  )
}
