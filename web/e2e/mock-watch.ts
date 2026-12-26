// The mock API's watchlists (contract "Watchlists"): none at first; POST /__e2e/watch-fixture starts from two.
import type { Watchlist } from '../src/lib/watch'
import { watchItem, watchlists, watchRows } from '../src/test/watch'

type Ctx = { s: object; body: any; id: string; req: { url?: string } }
type On = (method: string, path: string, handler: (c: Ctx) => unknown, status?: number) => unknown
type Failure = new (status: number, code: string, msg: string) => Error

export function registerWatch(on: On, Fail: Failure) {
  const kept = new WeakMap<object, Watchlist[]>()
  let made = 0
  const lists = (s: object) => {
    if (!kept.has(s)) kept.set(s, [])
    return kept.get(s)!
  }
  const add = (s: object, name: string) => {
    if (lists(s).some((l) => l.name.toLowerCase() === name.toLowerCase())) throw new Fail(409, 'conflict', 'You already have a list with this name.')
    const list: Watchlist = { id: `w-new-${++made}`, name, items: [] }
    lists(s).push(list)
    return list
  }
  const find = (s: object, id: string) => {
    const list = id === 'default' ? (lists(s)[0] ?? add(s, 'Watchlist')) : lists(s).find((l) => l.id === id)
    if (!list) throw new Fail(404, 'not_found', 'Not found.')
    return list
  }
  on('POST', '/__e2e/watch-fixture', ({ s }) => (kept.set(s, watchlists()), {}))
  on('GET', '/api/watchlists', ({ s }) => ({ lists: lists(s) }))
  on('POST', '/api/watchlists', ({ s, body }) => ({ list: add(s, body.name.trim()) }), 201)
  on('PATCH', '/api/watchlists/:id', ({ s, id, body }) => {
    const list = find(s, id)
    if (body.name) list.name = body.name.trim()
    if (body.order) {
      if ([...body.order].sort().join() !== list.items.map((i) => i.symbol).sort().join()) throw new Fail(409, 'conflict', 'This list changed elsewhere. Look at it again, then put it in order.')
      list.items.sort((a, b) => body.order.indexOf(a.symbol) - body.order.indexOf(b.symbol))
    }
    return { list }
  })
  on('DELETE', '/api/watchlists/:id', ({ s, id }) => void lists(s).splice(lists(s).indexOf(find(s, id)), 1), 204)
  on('GET', '/api/watchlists/:id/rows', ({ s, id }) => ({
    more: false,
    rows: find(s, id).items.map((i) => ({ ...(watchRows[i.symbol] ?? { ...watchRows.SMSN, price: null, change24hPct: null, fromHighPct: null, highSince: null, spark: [] }), ...i })),
  }))
  const symbolOf = (url = '') => decodeURIComponent(url.split('?')[0].split('/').at(-1)!)
  on('PUT', '/api/watchlists/:id/items/([^/]+)', ({ s, id, body, req }) => {
    const list = find(s, id)
    const symbol = symbolOf(req.url)
    let item = list.items.find((i) => i.symbol === symbol)
    const was = body.expect
    const asked = item && (body.note === undefined || body.note === item.note) && (body.target === undefined || body.target === item.target)
    if (was && !asked && (was.listed !== !!item || was.note !== (item?.note ?? '') || was.target !== (item?.target ?? null)))
      throw new Fail(409, 'conflict', 'This entry on your list changed after the card was made. Ask again for a fresh one.')
    if (!item) list.items.push((item = { ...watchItem(symbol), note: '', target: null }))
    if (body.note !== undefined) item.note = body.note
    if (body.target !== undefined) item.target = body.target
    return { list }
  })
  on('DELETE', '/api/watchlists/:id/items/([^/]+)', ({ s, id, req }) => {
    const list = find(s, id)
    list.items = list.items.filter((i) => i.symbol !== symbolOf(req.url))
    return { list }
  })
}
