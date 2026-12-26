// The mock API's "My rules" (contract §3): the rules a session saves are held against its paper orders. It knows the rules
// the browser tests use (stop, risk per trade, daily loss, total leverage, positions, earnings); the others read as fine.
import { liquidationPrice } from '../src/lib/perpMargin'
import type { CheckLine, CheckRequest, OrderCheck, Override, Overrides, PlanToday, RealRules, Rule, RuleKey, RuleSettings, SizeAnswer, SizeRequest } from '../src/lib/plan'
import type { OrderRequest, PerpRules, Portfolio } from '../src/lib/types'
import type { State } from './mock-api'

type Ctx = { s: State; body: any; q: URLSearchParams }
type Deps = {
  on: (method: string, path: string, handler: (c: Ctx) => unknown) => void
  refuse: (status: number, code: string, message: string) => Error
  portfolioOf: (s: State) => Portfolio
  mark: (symbol: string) => number
  perpRules: () => PerpRules
}
type Book = { zone: string; rules: Rule[]; pending: RuleSettings['pending']; past: Override[]; dayLoss: number; reached: string | null; real: RealRules['accounts'] }

const DAY = 86_400_000
const SLIP = 0.0002
const rule = (key: RuleKey, mode: Rule['mode'], value: number, losses = 0): Rule => ({ key, mode, value, unit: 'pct', losses })
const SUGGESTED = [
  rule('dayLoss', 'stop', 3), rule('weekLoss', 'stop', 6), rule('coolDown', 'remind', 60, 3), rule('stopRequired', 'remind', 0), rule('riskPerTrade', 'remind', 1), rule('openRisk', 'remind', 5),
  rule('totalLeverage', 'remind', 5), rule('positionLeverage', 'remind', 10), rule('positions', 'remind', 5), rule('correlated', 'remind', 200), rule('earnings', 'remind', 24), rule('rewardRisk', 'remind', 1.5),
]
const ORDER = SUGGESTED.map((r) => r.key)
const tomorrow = () => new Date((Math.floor(Date.now() / DAY) + 1) * DAY).toISOString()
const usd = (x: number) => (Math.abs(x) >= 100 ? `$${Math.round(x).toLocaleString('en-US')}` : `$${x.toFixed(2)}`)
const pct = (x: number) => `${Number(x.toFixed(Math.abs(x) >= 1 ? 1 : 2))}%`
const looser = (now: Rule, next: Rule | undefined) =>
  (now.mode === 'stop' || now.key === 'dayLoss' || now.key === 'weekLoss') &&
  (!next || (now.mode === 'stop' && next.mode !== 'stop') || now.unit !== next.unit || (['earnings', 'coolDown', 'rewardRisk'].includes(now.key) ? next.value < now.value : next.value > now.value))

export function mockPlan({ on, refuse, portfolioOf, mark, perpRules }: Deps) {
  const books = new WeakMap<State, Book>()
  const book = (s: State) => {
    if (!books.has(s)) books.set(s, { zone: '', rules: [], pending: [], past: [], dayLoss: 0, reached: null, real: [] })
    return books.get(s)!
  }
  const settings = (b: Book): RuleSettings => ({ timeZone: b.zone, nextTimeZone: null, rules: b.rules, pending: b.pending, suggested: SUGGESTED })
  const limitOf = (b: Book, p: Portfolio) => {
    const r = b.rules.find((x) => x.key === 'dayLoss')
    return r && (r.unit === 'usd' ? r.value : ((p.equity + b.dayLoss) * r.value) / 100)
  }

  function check(s: State, o: CheckRequest & { qty?: number }): OrderCheck {
    const b = book(s)
    const p = portfolioOf(s)
    const price = o.price ?? mark(o.symbol)
    const dir = o.side === 'buy' ? 1 : -1
    const held = p.positions.find((x) => x.symbol === o.symbol)
    const qty = (o.qty ?? o.notional / price) * dir
    const after = (held?.qty ?? 0) + qty
    const answer = (lines: CheckLine[]): OrderCheck => ({
      level: lines.some((l) => l.level === 'blocked') ? 'blocked' : lines.some((l) => l.level === 'careful') ? 'careful' : 'ok', lines, rules: b.rules.length, fits: true, price })
    if (Math.abs(after) <= Math.abs(held?.qty ?? 0)) return answer([{ key: 'reduces', level: 'ok', tick: false, text: 'This only takes risk off, so no rule stands in its way.' }])
    const stop = o.stopLoss ?? held?.stopLoss ?? null
    const leverage = o.leverage ?? 5
    const { feeRate, symbols } = perpRules()
    const others = p.positions.filter((x) => x !== held).reduce((a, x) => a + (x.perp?.maintenanceMargin ?? 0), 0)
    const liq = p.perp && symbols[o.symbol] ? liquidationPrice(symbols[o.symbol], feeRate, after, price, p.equity - Math.abs(qty) * price * (feeRate + SLIP), others) : null
    const lines: CheckLine[] = []
    for (const r of [...b.rules].sort((x, y) => ORDER.indexOf(x.key) - ORDER.indexOf(y.key))) {
      const say = (broken: string | null, fine: string) =>
        lines.push(broken ? { key: r.key, level: r.mode === 'stop' ? 'blocked' : 'careful', tick: r.mode === 'remind', text: broken } : { key: r.key, level: 'ok', tick: false, text: fine })
      const risk = Math.abs(after) * (stop == null ? price : Math.abs(price - stop))
      const share = (risk / p.equity) * 100
      const gross = p.positions.filter((x) => x !== held).reduce((a, x) => a + Math.abs(x.qty * x.markPrice), Math.abs(after) * price) / p.equity
      if (r.key === 'dayLoss') {
        const limit = limitOf(b, p)!
        const text = r.unit === 'usd' ? usd(limit) : `${pct(r.value)} (${usd(limit)})`
        say(b.reached && b.dayLoss < limit ? `You were down ${usd(limit)} earlier today, past your limit of ${text}. A limit stays reached, so nothing new until tomorrow. Closing or reducing still works.` : b.dayLoss >= limit ? `You are down ${usd(b.dayLoss)} today and your limit is ${text}, so nothing new until tomorrow. Closing or reducing still works.` : null, `-${usd(b.dayLoss)} today, limit ${text}.`)
      } else if (r.key === 'stopRequired') say(stop == null ? `No stop on ${o.symbol}. Your rule is that every position has one.` : null, `Stop set at ${usd(stop ?? 0)}.`)
      else if (r.key === 'riskPerTrade')
        say(share > r.value ? `${stop == null ? 'With no stop this position can lose' : 'This position loses'} ${usd(risk)}${stop == null ? '' : ' at its stop'}, ${pct(share)} of your equity. Your limit is ${pct(r.value)}.` : null, `Risks ${usd(risk)}, ${pct(share)} of your equity; limit ${pct(r.value)}.`)
      else if (r.key === 'totalLeverage')
        say(gross > r.value ? `This takes your positions to ${gross.toFixed(2)}× your equity (${usd(gross * p.equity)}). Your limit is ${r.value}×.` : null, `Positions worth ${gross.toFixed(2)}× your equity; limit ${r.value}×.`)
      else if (r.key === 'positions') {
        const n = p.positions.length + (held ? 0 : 1)
        say(!held && n > r.value ? `This would be open position number ${n}. Your limit is ${r.value}.` : null, `${n} positions open with this one; limit ${r.value}.`)
      } else if (r.key === 'earnings') lines.push({ key: r.key, level: 'unknown', tick: false, text: `Foretrade doesn't know when ${o.symbol} reports next, so check its earnings date yourself.` })
      else say(null, `${r.key}: fine.`)
    }
    if (liq != null) {
      const move = `At ${leverage}× a ${pct(Math.abs(liq / price - 1) * 100)} ${after > 0 ? 'fall' : 'rise'} liquidates the whole account.`
      if (stop != null && (liq - stop) * after >= 0) lines.push({ key: 'liquidation', level: 'careful', tick: false, text: `${move} Your stop is ${pct(Math.abs(stop / price - 1) * 100)} away, so it would be liquidated first.` })
      else if (stop == null && Math.abs(liq / price - 1) < 0.3) lines.push({ key: 'liquidation', level: 'careful', tick: false, text: `${move} There is no stop before that.` })
    }
    return answer(lines)
  }

  on('GET', '/api/plan/rules', ({ s }) => settings(book(s)))
  on('PUT', '/api/plan/rules', ({ s, body }) => {
    const b = book(s)
    if (!body.timeZone) throw refuse(400, 'bad_request', 'Pick a time zone, such as Asia/Jakarta.')
    if (!Array.isArray(body.rules)) throw refuse(400, 'bad_request', 'Send the whole list of rules.')
    const want = body.rules as Rule[]
    b.zone = body.timeZone
    b.pending = []
    b.rules = ORDER.flatMap((key) => {
      const now = b.rules.find((r) => r.key === key)
      const next = want.find((r) => r.key === key)
      if (now && looser(now, next)) {
        b.pending.push({ key, rule: next ?? null, at: tomorrow() })
        return [now]
      }
      return next ? [next] : []
    })
    return settings(b)
  })
  on('GET', '/api/plan/today', ({ s }): PlanToday => {
    const b = book(s)
    const p = portfolioOf(s)
    const day = b.rules.find((r) => r.key === 'dayLoss')
    const limit = limitOf(b, p) ?? null
    const from = p.equity + b.dayLoss
    const pnl = { pnl: -b.dayLoss, pnlPct: (-b.dayLoss / from) * 100 }
    const risk = p.positions.reduce((a, x) => a + Math.abs(x.qty) * (x.stopLoss == null ? x.markPrice : Math.abs(x.markPrice - x.stopLoss)), 0)
    return {
      timeZone: b.zone, rules: b.rules.length, equity: p.equity,
      day: { endsAt: tomorrow(), ...pnl, limitUsd: limit, mode: day?.mode ?? '', hit: limit != null && (!!b.reached || b.dayLoss >= limit), reachedAt: b.reached },
      week: { endsAt: tomorrow(), ...pnl, limitUsd: null, mode: '', hit: false, reachedAt: null },
      openRiskUsd: risk, openRiskPct: (Math.min(risk, p.equity) / p.equity) * 100, unstopped: p.positions.filter((x) => x.stopLoss == null).map((x) => x.symbol),
      leverage: p.positions.reduce((a, x) => a + Math.abs(x.qty * x.markPrice), 0) / p.equity, positions: p.positions.length, losingStreak: 0, coolDownUntil: null,
    }
  })
  on('GET', '/api/plan/real', ({ s }): RealRules => ({ timeZone: book(s).zone, rules: book(s).rules.length, accounts: book(s).real }))
  on('POST', '/api/plan/check', ({ s, body }) => check(s, body as CheckRequest))
  on('POST', '/api/plan/size', ({ s, body }): SizeAnswer => {
    const r = body as SizeRequest
    const p = portfolioOf(s)
    const entry = r.entry ?? mark(r.symbol)
    const equity = r.equity ?? p.equity
    const dir = r.side === 'buy' ? 1 : -1
    const range = entry * 0.03
    const stops = [1, 1.5, 2].map((ranges) => ({ ranges, price: Number((entry - dir * ranges * range).toPrecision(5)), pct: ranges * 3 }))
    const base = { equity, entry, range: { usd: range, pct: 3 }, stops }
    if (r.stopLoss == null) return { ...base, size: null }
    if (dir * (entry - r.stopLoss) <= 0) throw refuse(400, 'bad_request', `For a ${dir > 0 ? 'long' : 'short'}, the stop must be ${dir > 0 ? 'below' : 'above'} the entry.`)
    const fee = r.equity != null ? (r.feePct ?? 0.05) / 100 : p.perp ? p.perp.feeRate : 0.001
    const [fill, exit] = [entry * (1 + dir * SLIP), r.stopLoss * (1 - dir * SLIP)]
    const riskUsd = (equity * r.riskPct) / 100
    const qty = riskUsd / (dir * (fill - exit) + fee * (fill + exit))
    const leverage = r.equity != null || p.perp ? (r.leverage ?? 5) : 0
    // One tier of 1/leverage margin less 3% maintenance is enough here; the API has the published tiers.
    const liquidation = !leverage ? null : r.margin === 'isolated' ? entry * (1 - dir * Math.max(1 / leverage - 0.03, 0.005)) : Math.max(0, entry - (dir * equity) / qty) || null
    const stopPct = Math.abs(r.stopLoss / entry - 1) * 100
    const liquidated = liquidation != null && (liquidation - r.stopLoss) * dir >= 0
    const margin = leverage ? (qty * fill) / leverage : 0
    return {
      ...base,
      size: {
        qty, notional: qty * fill, riskUsd, costs: riskUsd - qty * Math.abs(entry - r.stopLoss), stopPct, leverage, margin, fits: margin <= equity, liquidated, liquidation,
        warning: liquidated ? `At ${leverage}× a ${pct(Math.abs(liquidation / entry - 1) * 100)} ${dir > 0 ? 'fall' : 'rise'} ends this position. Your stop is ${pct(stopPct)} away, so it would be liquidated first.` : '',
      },
    }
  })
  on('GET', '/api/plan/overrides', ({ s, q }): Overrides => {
    const { past } = book(s)
    const lost = new Set(past.filter((o) => (o.pnl ?? 0) < 0).map((o) => o.tradeId)).size
    return { days: Number(q.get('days') ?? 90), overrides: past, worst: { trades: lost, broke: lost } }
  })
  /** Test only: how far down the account is today, when it reached its limit, its real accounts, and rules it went past before. */
  on('POST', '/__e2e/plan', ({ s, body }) => {
    Object.assign(book(s), body)
    return {}
  })

  /** Throws what the API answers when an order breaks a rule; the result keeps the ticked reminders with the trade. */
  return function hold(s: State, o: OrderRequest) {
    const b = book(s)
    if (!b.rules.length) return () => {}
    const { lines } = check(s, { ...o, notional: o.notional ?? 0 })
    const stop = lines.find((l) => l.level === 'blocked')
    if (stop) throw refuse(409, 'rule_blocked', stop.text)
    const asks = lines.filter((l) => l.tick)
    const open = asks.find((l) => !o.accept?.includes(l.key))
    if (open) throw refuse(409, 'rule_reminder', `${open.text} Tick the reminder to go on.`)
    return (tradeId: string) =>
      void b.past.unshift(...asks.map((l) => ({ tradeId, symbol: o.symbol, side: o.side, key: l.key as RuleKey, text: l.text, ticked: true, at: new Date().toISOString(), pnl: null })))
  }
}
