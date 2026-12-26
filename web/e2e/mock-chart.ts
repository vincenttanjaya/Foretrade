// Chart drawings and the move of a price alert in the mock API (contract "Chart drawings", "Automations"). Kept per session.
import type { Drawing } from '../src/lib/chartnotes'
import type { Alert } from '../src/lib/types'
import type { State } from './mock-api'

type Request = { s: State; id: string; q: URLSearchParams; body: unknown }
type Register = (method: string, path: string, handler: (r: Request) => unknown, status?: number) => void
type Fail = new (status: number, code: string, message: string) => Error

const states = new WeakMap<State, Map<string, Drawing>>()
const drawingsOf = (s: State) => {
  if (!states.has(s)) states.set(s, new Map())
  return states.get(s)!
}
const POINTS = { hline: 1, text: 1, trend: 2, zone: 2, fib: 2 }

/** `markOf` is the price an alert is checked against, in its own currency. */
export function registerChart(on: Register, Fail: Fail, alerts: (s: State) => Alert[], markOf: (symbol: string, currency?: string | null) => number) {
  const bad = (message: string) => new Fail(400, 'bad_request', message)
  on('GET', '/api/chart/drawings', ({ s, q }) => ({ drawings: [...drawingsOf(s).values()].filter((d) => d.symbol === q.get('symbol')) }))
  on('PUT', '/api/chart/drawings/:id', ({ s, id, body }) => {
    const d = { ...(body as Drawing), id }
    if (d.points?.length !== POINTS[d.kind]) throw bad(`A ${d.kind} takes ${POINTS[d.kind]} points.`)
    if (d.points.some((p) => !(p.t > 0 && p.price > 0))) throw bad('Each point needs a time and a price above zero.')
    if (d.kind === 'text' && !d.text?.trim()) throw bad('Write the note first.')
    const old = drawingsOf(s).get(id)
    if (old && (old.symbol !== d.symbol || old.kind !== d.kind)) throw new Fail(409, 'conflict', "This id is another drawing's.")
    drawingsOf(s).set(id, d)
    return { drawing: d }
  })
  on('DELETE', '/api/chart/drawings/:id', ({ s, id }) => {
    if (!drawingsOf(s).delete(id)) throw new Fail(404, 'not_found', 'Not found.')
  }, 204)
  on('PATCH', '/api/alerts/:id', ({ s, id, body }) => {
    const a = alerts(s).find((x) => x.id === id)
    if (!a) throw new Fail(404, 'not_found', 'Not found.')
    if (a.status !== 'active') throw new Fail(409, 'conflict', 'This alert is no longer active.')
    if (a.trigger !== 'price') throw bad('Only a price alert has a level to move.')
    const { price } = body as { price: number }
    const now = markOf(a.symbol, a.currency)
    if (!(price > 0) || price === now) throw bad('price must be a level above or below the price now.')
    const op = price > now ? 'above' : 'below'
    if (op !== a.op && a.action !== 'notify') throw bad(`${a.symbol} is already ${a.op} $${price.toFixed(2)} (now $${now.toFixed(2)}).`)
    Object.assign(a, { op, price })
    return { alert: a }
  })
}
