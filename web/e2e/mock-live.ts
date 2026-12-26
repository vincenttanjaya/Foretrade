// The mock API's real trades (contract "My trades"): any address has an account with the positions below, except
// one that ends in 0000. Positions entered by hand and imported files are kept; their maths is the server's, simplified.
import { randomUUID } from 'node:crypto'
import type { LiveAccount, LiveExit, LiveFill, LivePosition, LiveSnapshot } from '../src/lib/live'
import { checkKey, EXCHANGES, needsKey } from './mock-exchange-keys'

type Ctx = { s: object; body: any; q: URLSearchParams; id: string }
type On = (method: string, path: string, handler: (c: Ctx) => unknown, status?: number) => unknown
type Failure = new (status: number, code: string, msg: string) => Error

const MARKS: Record<string, number> = { NVDA: 180, TSLA: 400, SMSN: 62.5, BTC: 88_000 }
const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString()

type Seed = Partial<LivePosition> & Pick<LivePosition, 'symbol' | 'side' | 'qty' | 'entry'>
function position(accountId: string, equity: number | null, x: Seed & { stopAt?: number | null; targetAt?: number | null }): LivePosition {
  const { stopAt, targetAt, ...seed } = x
  const mark = seed.mark ?? MARKS[seed.symbol] ?? null
  const sign = seed.side === 'long' ? 1 : -1
  const margin = seed.leverage ? (seed.qty * seed.entry) / seed.leverage : null
  const pnl = mark == null ? null : (mark - seed.entry) * seed.qty * sign
  const liquidationPrice = seed.liquidationPrice ?? null
  const exit = (price: number | null | undefined): LiveExit | null =>
    price == null
      ? null
      : {
          price, movePct: mark && ((price - mark) / mark) * 100, change: mark && (price - mark) * seed.qty * sign, pnl: (price - seed.entry) * seed.qty * sign, coversPct: 100,
          pastLiquidation: liquidationPrice != null && (price - liquidationPrice) * sign <= 0,
        }
  const target = exit(targetAt)
  return {
    id: '', accountId, known: seed.symbol in MARKS, venueSymbol: `${seed.symbol}USDT`, mark, markSource: 'PopDEX', notional: mark && mark * seed.qty, leverage: null,
    marginMode: 'cross', margin, unrealizedPnl: pnl, unrealizedPctMargin: margin && pnl && (pnl / margin) * 100, unrealizedPctEquity: equity && pnl && (pnl / equity) * 100,
    liquidationPrice, liquidationMovePct: liquidationPrice && mark ? ((liquidationPrice - mark) / mark) * 100 : null, liquidationEstimated: false, liquidationUnknown: '', stopped: false,
    stops: stopAt == null ? 'none' : 'set', stop: exit(stopAt), target: target && { ...target, pastLiquidation: false }, fundingPaid: null, fundingRatePct: 0.0012,
    fundingPerDay: mark && -sign * mark * seed.qty * 0.000012 * 24, fees: 0, openedAt: ago(60 * 52), partial: false, ...seed,
  }
}

/** An account at an exchange: one position in danger without a stop, one with a stop, one whose stop is useless. */
export function followed(address: string, label: string, venue: keyof typeof EXCHANGES = 'popdex'): LiveAccount {
  const id = randomUUID()
  const equity = 6_200
  return total({
    ...blank(id, venue, label || EXCHANGES[venue], address), estimated: false, syncedAt: ago(0.6), equity, freeMargin: 2_900, marginRatioPct: 31.4,
    positions: [
      position(id, equity, { symbol: 'TSLA', side: 'short', qty: 20, entry: 391.4, leverage: 10, liquidationPrice: 455.2, stopAt: 470, fundingPaid: 3.1, fees: 4.7 }),
      position(id, equity, { symbol: 'SMSN', venueSymbol: 'SAMSUNGUSDT', side: 'long', qty: 640, entry: 66.1, leverage: 20, liquidationPrice: 59.7, fundingPaid: -41.62, fees: 25.4 }),
      position(id, equity, { symbol: 'NVDA', side: 'long', qty: 55, entry: 171.5, leverage: 20, liquidationPrice: 118.4, stopAt: 165, targetAt: 210, fundingPaid: -6.2, fees: 5.66 }),
      position(id, equity, { symbol: 'NEWCO', side: 'long', qty: 12, entry: 20, mark: 21, leverage: 5, liquidationPrice: null }),
    ].map((p) => ({ ...p, markSource: EXCHANGES[venue] })),
    history: { fills: 214, first: ago(60 * 24 * 80), last: ago(90), complete: true, limited: false },
  })
}

function blank(id: string, venue: LiveAccount['venue'], label: string, address = ''): LiveAccount {
  return {
    id, venue, label, address, createdAt: ago(0), estimated: !(venue in EXCHANGES), key: null, syncedAt: null, problem: '', balance: null, balanceAt: null, equity: null, freeMargin: null, marginRatioPct: null,
    notional: 0, effectiveLeverage: null, unrealizedPnl: null, fundingPerDay: null, positions: [], history: { fills: 0, first: null, last: null, complete: true, limited: false },
  }
}

function total(a: LiveAccount): LiveAccount {
  const sum = (f: (p: LivePosition) => number | null) => a.positions.reduce((n, p) => n + (f(p) ?? 0), 0)
  a.positions.sort((x, y) => Math.abs(x.liquidationMovePct ?? Infinity) - Math.abs(y.liquidationMovePct ?? Infinity))
  a.notional = sum((p) => p.notional)
  a.unrealizedPnl = sum((p) => p.unrealizedPnl)
  a.fundingPerDay = a.positions.length ? sum((p) => p.fundingPerDay) : null
  if (a.balance != null) a.equity = a.balance + a.unrealizedPnl
  a.effectiveLeverage = a.equity ? a.notional / a.equity : null
  return a
}

/** What the page shows for `body`, as the server estimates it (isolated: liquidated when 40% of the margin is left). */
function byHand(accountId: string, id: string, b: any): LivePosition {
  const venueSymbol = String(b.symbol).toUpperCase()
  const symbol = venueSymbol.replace(/USD[TC]$/, '')
  const liquidationPrice = symbol in MARKS ? b.entry * (1 - (b.side === 'long' ? 1 : -1) * (0.4 / b.leverage)) : null
  return position(accountId, null, {
    id, symbol, venueSymbol, side: b.side, qty: b.qty, entry: b.entry, leverage: b.leverage, stopAt: b.stop, targetAt: b.target, fees: b.fees ?? 0, markSource: symbol in MARKS ? 'Hyperliquid' : '',
    marginMode: 'isolated', liquidationPrice, liquidationEstimated: liquidationPrice != null, liquidationUnknown: liquidationPrice == null ? 'price' : '', openedAt: b.openedAt ?? ago(0),
  })
}

/** Returns the accounts of a session, for the mocks that look at them. */
export function registerLive(on: On, Fail: Failure): (s: object) => LiveAccount[] {
  const books = new WeakMap<object, { accounts: LiveAccount[]; fills: LiveFill[] }>()
  const of = (s: object) => books.get(s) ?? books.set(s, { accounts: [], fills: [] }).get(s)!
  const bad = (msg: string) => new Fail(400, 'bad_request', msg)
  const missing = () => new Fail(404, 'not_found', 'Not found.')
  const account = (s: object, id: string) => {
    const a = of(s).accounts.find((x) => x.id === id)
    if (!a) throw missing()
    return a
  }
  const make = (s: object, a: LiveAccount) => {
    if (of(s).accounts.length >= 5) throw new Fail(409, 'conflict', 'You can have 5 accounts here. Remove one first.')
    of(s).accounts.push(a)
    return a
  }
  const own = (s: object, venue: 'manual' | 'import', id?: string) =>
    id ? account(s, id) : (of(s).accounts.find((a) => a.venue === venue) ?? make(s, blank(randomUUID(), venue, venue === 'manual' ? 'By hand' : 'Imported')))
  const holding = (s: object, id: string) => {
    for (const a of of(s).accounts) for (const p of a.positions) if (p.id === id) return { a, p }
    throw missing()
  }
  const record = (s: object, a: LiveAccount, f: Partial<LiveFill>) => {
    of(s).fills.unshift({
      accountId: a.id, id: randomUUID(), symbol: '', venueSymbol: '', side: 'buy', positionSide: '', qty: 0, price: 0, fee: 0, feeAsset: 'USD', realizedPnl: null, orderId: '', maker: null, cause: '',
      at: ago(0), ...f,
    })
    a.history = { ...a.history, fills: a.history.fills + 1, first: a.history.first ?? ago(0), last: ago(0) }
  }

  on('GET', '/api/live', ({ s }): LiveSnapshot => ({ at: ago(0), accounts: of(s).accounts }))
  on('GET', '/api/live/fills', ({ s, q }) => ({ fills: of(s).fills.slice(0, Number(q.get('limit') ?? 50)) }))
  on('POST', '/api/live/accounts', ({ s, body }) => {
    if (needsKey(body.venue)) {
      const key = checkKey(Fail, body.venue, body)
      return { account: make(s, { ...followed('', body.label, body.venue), key }), subaccounts: [] }
    }
    if (body.venue !== 'popdex') return { account: make(s, total({ ...blank(randomUUID(), body.venue, body.label || 'By hand'), balance: body.balance ?? null })), subaccounts: [] }
    const address = String(body.address).toLowerCase()
    if (!/^0x[0-9a-f]{40}$/.test(address)) throw bad('A wallet address is 0x followed by 40 characters, 0 to 9 and a to f. Copy it from the exchange or your wallet.')
    if (address.endsWith('0000')) throw bad('PopDEX has no account at this address. Check that it is the wallet you trade with there, and that it has made a deposit.')
    const same = of(s).accounts.find((a) => a.address === address)
    if (same) throw new Fail(409, 'conflict', `You already follow this address, as “${same.label}”.`)
    const a = make(s, followed(address, body.label))
    record(s, a, { symbol: 'NVDA', venueSymbol: 'NVDAUSDT', side: 'buy', positionSide: 'long', qty: 55, price: 171.5, fee: 5.66, feeAsset: 'USDT', realizedPnl: 0 })
    record(s, a, { symbol: 'BTC', venueSymbol: 'BTCUSDT', side: 'sell', positionSide: 'long', qty: 0.02, price: 87_100, fee: 1.05, feeAsset: 'USDT', realizedPnl: -61.4, cause: 'stop' })
    return { account: a, subaccounts: [] }
  }, 201)
  on('PATCH', '/api/live/accounts/:id', ({ s, id, body }) => {
    const a = account(s, id)
    if (body.label) a.label = body.label
    if ('balance' in body) Object.assign(a, { balance: body.balance, balanceAt: body.balance == null ? null : ago(0), equity: null })
    return { account: total(a) }
  })
  on('PUT', '/api/live/accounts/:id/key', ({ s, id, body }) => {
    const a = account(s, id)
    if (!needsKey(a.venue)) throw bad('This account is read without a key.')
    return { account: Object.assign(a, { key: checkKey(Fail, a.venue, body), problem: '', syncedAt: ago(0) }) }
  })
  on('DELETE', '/api/live/accounts/:id', ({ s, id }) => {
    const book = of(s)
    account(s, id)
    book.accounts = book.accounts.filter((a) => a.id !== id)
    book.fills = book.fills.filter((f) => f.accountId !== id)
  }, 204)

  on('POST', '/api/live/positions', ({ s, body }) => {
    if (!(body.qty > 0) || !(body.entry > 0) || !(body.leverage >= 1)) throw bad('The size must be more than 0.')
    const a = own(s, 'manual', body.accountId)
    const p = byHand(a.id, randomUUID(), body)
    a.positions.push(p)
    record(s, a, { symbol: p.symbol, venueSymbol: p.venueSymbol, side: p.side === 'long' ? 'buy' : 'sell', positionSide: p.side, qty: p.qty, price: p.entry, orderId: p.id, realizedPnl: 0 })
    return { account: total(a), positionId: p.id }
  }, 201)
  on('PUT', '/api/live/positions/:id', ({ s, id, body }) => {
    const { a, p } = holding(s, id)
    a.positions[a.positions.indexOf(p)] = byHand(a.id, id, body)
    return { account: total(a) }
  })
  on('POST', '/api/live/positions/:id/close', ({ s, id, body }) => {
    const { a, p } = holding(s, id)
    const qty = body.qty ?? p.qty
    if (qty > p.qty) throw bad('That is more than the position holds.')
    const realizedPnl = (body.price - p.entry) * qty * (p.side === 'long' ? 1 : -1)
    const left = { symbol: p.venueSymbol, side: p.side, qty: p.qty - qty, entry: p.entry, leverage: p.leverage, stop: p.stop?.price, target: p.target?.price, openedAt: p.openedAt }
    a.positions = a.positions.flatMap((x) => (x !== p ? [x] : left.qty > 0 ? [byHand(a.id, id, left)] : []))
    if (a.balance != null) a.balance += realizedPnl - (body.fee ?? 0)
    record(s, a, { symbol: p.symbol, venueSymbol: p.venueSymbol, side: p.side === 'long' ? 'sell' : 'buy', positionSide: p.side, qty, price: body.price, fee: body.fee ?? 0, orderId: p.id, realizedPnl })
    return { account: total(a), realizedPnl }
  })
  on('DELETE', '/api/live/positions/:id', ({ s, id }) => {
    const { a, p } = holding(s, id)
    a.positions = a.positions.filter((x) => x !== p)
    of(s).fills = of(s).fills.filter((f) => f.orderId !== id)
    total(a)
  }, 204)

  // time,symbol,side,qty,price only; each row opens or adds to a position.
  const read = (csv: string) => {
    const [head, ...lines] = csv.trim().split(/\r?\n/)
    if (head !== 'time,symbol,side,qty,price') throw bad('No header row found. The first row must name the columns: time, symbol, side, qty and price.')
    const errors: { row: number; message: string }[] = []
    const fills: LiveFill[] = lines.flatMap((line, i) => {
      const [time, venueSymbol, side, qty, price] = line.split(',')
      if (side === 'buy' || side === 'sell')
        return [{
          accountId: '', id: line, symbol: venueSymbol.replace(/USD[TC]$/, ''), venueSymbol, side, positionSide: '' as const, qty: Number(qty), price: Number(price), fee: 0, feeAsset: '', realizedPnl: null,
          orderId: '', maker: null, cause: '' as const, at: new Date(`${time.replace(' ', 'T')}Z`).toISOString(),
        }]
      errors.push({ row: i + 2, message: 'The side must be buy or sell.' })
      return []
    })
    const open = (id: string) =>
      [...new Set(fills.map((f) => f.symbol))].flatMap((symbol) => {
        const mine = fills.filter((f) => f.symbol === symbol)
        const qty = mine.reduce((n, f) => n + (f.side === 'buy' ? f.qty : -f.qty), 0)
        return qty > 0 ? [position(id, null, { symbol, side: 'long', qty, entry: mine[0].price, stops: 'unknown', marginMode: '', markSource: 'Hyperliquid', openedAt: mine[0].at })] : []
      })
    return { rows: lines.length, fills, errors, open }
  }
  on('POST', '/api/live/import/preview', ({ s, body }) => {
    const { rows, fills, errors, open } = read(body.csv)
    const symbols = [...new Set(fills.map((f) => f.symbol))].map((symbol) => ({ venueSymbol: `${symbol}USDT`, symbol: symbol in MARKS ? symbol : '', fills: fills.filter((f) => f.symbol === symbol).length }))
    const known = fills.filter((f) => of(s).fills.some((x) => x.accountId === body.accountId && x.id === f.id)).length
    return {
      rows, fills: fills.length, known, errorCount: errors.length, errors, timeZone: '', first: fills[0]?.at ?? null, last: fills.at(-1)?.at ?? null, symbols, sample: fills.slice(0, 5), open: open(''),
    }
  })
  on('POST', '/api/live/import', ({ s, body }) => {
    const { fills, errors, open } = read(body.csv)
    const a = own(s, 'import', body.accountId)
    const fresh = fills.filter((f) => !of(s).fills.some((x) => x.accountId === a.id && x.id === f.id))
    for (const f of fresh) record(s, a, { ...f, accountId: a.id })
    a.positions = open(a.id)
    return { account: total(a), added: fresh.length, known: fills.length - fresh.length, skipped: errors.length }
  })
  /** The accounts of a session, for the routes that read them (mock-risk.ts). */
  return (s: object) => of(s).accounts
}
