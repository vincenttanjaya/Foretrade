// Conviction ideas for the mock API. fixtures/value.json holds answers recorded from the real handlers (invented accounts
// run through the Go measures), so the page is built against exact API output. mock-api.ts registers `valueRoutes`.
import { randomUUID } from 'node:crypto'
import type { Credits } from '../src/lib/types'
import type { Fit, Idea, IdeaBoard, IdeaNote, IdeaSave, IdeaStock } from '../src/lib/value'
import raw from './fixtures/value.json' with { type: 'json' }
import { proof } from './fixtures/value-proof'

const fixture = raw as unknown as { board: Omit<IdeaBoard, 'counts' | 'total'>; stocks: Record<string, IdeaStock> }

type Owner = { credits: Credits }
type Mine = { saves: Map<string, IdeaSave>; notes: Map<string, IdeaNote>; reads: Map<string, number> }
const owners = new WeakMap<Owner, Mine>()
const mine = (s: Owner): Mine => {
  let m = owners.get(s)
  if (!m) owners.set(s, (m = { saves: new Map(), notes: new Map(), reads: new Map() }))
  return m
}

type Ctx = { s: Owner; body: any; q: URLSearchParams; id: string }
type On = (method: string, path: string, handler: (c: Ctx) => unknown, status?: number) => unknown
type Tools = { fail: (status: number, code: string, message: string) => Error; spend: (s: any, cost: number) => Credits }

const IDEAS: Fit[] = ['fits', 'fits_warnings', 'close']

/** The recorded company, or for one that only has a row in the list, a recorded one under its name. */
function stockOf(symbol: string): IdeaStock | null {
  if (fixture.stocks[symbol]) return structuredClone(fixture.stocks[symbol])
  const i = fixture.board.ideas.find((x) => x.symbol === symbol)
  if (!i) return null
  const like = i.fit === 'not_enough' ? 'AMZN' : i.fit === 'no' ? 'UNH' : 'META'
  const { symbol: s, name, venue, perp, region, sector, currency, reason, summary } = i
  return { ...structuredClone(fixture.stocks[like]), symbol: s, name, venue, perp, region, sector, currency, reason, summary }
}

export function valueRoutes(on: On, { fail, spend }: Tools) {
  const need = (symbol: string) => {
    const s = stockOf(decodeURIComponent(symbol).toUpperCase())
    if (!s) throw fail(404, 'not_found', 'No company accounts for that symbol.')
    return s
  }

  on('GET', '/api/value/ideas', ({ s, q }): IdeaBoard => {
    const saves = mine(s).saves
    const text = (q.get('q') ?? '').toLowerCase()
    const all = fixture.board.ideas.map((i): Idea => ({ ...i, saved: saves.has(i.symbol) })).filter((i) =>
      (!q.get('perp') || i.perp) && (!q.get('saved') || i.saved) && (!q.get('region') || i.region === q.get('region')) &&
      (!q.get('sector') || i.sector === q.get('sector')) && (!text || `${i.symbol} ${i.name}`.toLowerCase().includes(text)))
    const counts: Record<Fit, number> = { fits: 0, fits_warnings: 0, close: 0, no: 0, not_enough: 0 }
    for (const i of all) counts[i.fit]++
    const fit = q.get('fit')
    const rows = all.filter((i) => !fit || (fit === 'ideas' ? IDEAS.includes(i.fit) : i.fit === fit))
    const last = Number.POSITIVE_INFINITY
    if (q.get('sort') === 'pe') rows.sort((a, b) => (a.pe ?? last) - (b.pe ?? last))
    if (q.get('sort') === 'fall') rows.sort((a, b) => (a.from52wPct ?? last) - (b.from52wPct ?? last))
    if (q.get('sort') === 'growth') rows.sort((a, b) => (b.epsGrowthPct ?? -last) - (a.epsGrowthPct ?? -last))
    const from = Number(q.get('offset') ?? 0)
    return { ...fixture.board, ideas: rows.slice(from, from + Number(q.get('limit') || 50)), total: rows.length, counts }
  })

  on('GET', '/api/value/record', () => proof)

  on('GET', '/api/value/stocks/:id', ({ s, id }): IdeaStock => {
    const stock = need(id)
    const m = mine(s)
    const note = [...m.notes.values()].filter((n) => n.symbol === stock.symbol).at(-1) ?? null
    return { ...stock, saved: m.saves.get(stock.symbol) ?? null, note }
  })

  on('PUT', '/api/value/saves/:id', ({ s, id }): IdeaSave => {
    const stock = need(id)
    const saves = mine(s).saves
    if (!saves.has(stock.symbol)) saves.set(stock.symbol, { at: new Date().toISOString(), price: stock.price || null, currency: stock.currency })
    return saves.get(stock.symbol)!
  })
  on('DELETE', '/api/value/saves/:id', ({ s, id }) => void mine(s).saves.delete(need(id).symbol), 204)

  // A note is written on its second read. UnitedHealth's always fails, so a failure and its refund can be seen.
  on('POST', '/api/value/notes', ({ s, body }): { note: IdeaNote; credits: Credits } => {
    const stock = need(String(body.symbol ?? ''))
    const m = mine(s)
    if ([...m.notes.values()].some((n) => n.symbol === stock.symbol && n.status === 'running')) throw fail(409, 'conflict', 'A note on this stock is already being written.')
    if (!stock.price) throw fail(409, 'conflict', 'Nothing is measured for this stock yet.')
    const credits = spend(s, stock.noteCost)
    const note: IdeaNote = { id: randomUUID(), symbol: stock.symbol, status: 'running', createdAt: new Date().toISOString(), finishedAt: null,
      price: stock.price, priceDate: stock.priceDate, currency: stock.currency, note: null, sources: [], error: '', credits: stock.noteCost, refunded: false }
    m.notes.set(note.id, note)
    return { note, credits }
  }, 201)
  on('GET', '/api/value/notes/:id', ({ s, id }): IdeaNote => {
    const m = mine(s)
    const n = m.notes.get(id)
    if (!n) throw fail(404, 'not_found', 'Note not found.')
    const reads = (m.reads.get(id) ?? 0) + 1
    m.reads.set(id, reads)
    if (n.status !== 'running' || reads < 2) return n
    const finishedAt = new Date().toISOString()
    if (n.symbol === 'UNH') {
      s.credits = { ...s.credits, used: s.credits.used - n.credits }
      Object.assign(n, { status: 'failed', finishedAt, error: 'No recent coverage of UnitedHealth Group could be found. Your credits were returned.', refunded: true })
    } else Object.assign(n, { status: 'done', finishedAt, ...written(need(n.symbol)) })
    return n
  })
}

const written = (s: IdeaStock): Pick<IdeaNote, 'note' | 'sources'> => ({
  note: {
    whatHappened: [
      { text: 'The company raised its spending plan for data centres for the second time this year.', by: '', sources: [1] },
      { text: 'Two brokers cut their price targets the same week, citing the slower payback.', by: '', sources: [2] },
    ],
    verdict: 'temporary',
    verdictWhy: { text: 'Its outlook for revenue was kept, and the extra spending is planned to peak next year.', by: '', sources: [1, 3] },
    marketFears: [{ text: `That the spending does not earn its cost back, even at a P/E of ${s.measures.find((m) => m.key === 'pe')?.text ?? 'n/a'}.`, by: '', sources: [2] }],
    provesRight: [{ text: 'Operating margin holds while spending rises.', by: 'the next two quarterly reports', sources: [3] }],
    provesWrong: [{ text: 'The full-year revenue outlook is cut.', by: 'the next quarterly report', sources: [] }],
    bearCase: { text: 'Spending on this scale has cut returns before, and new shares are already diluting owners.', by: '', sources: [2] },
    thesis: { statement: 'Heavy spending is temporary and the core business keeps growing.', invalidation: 'The full-year revenue outlook is cut, or operating margin falls two quarters in a row.' },
    dropped: 1,
  },
  sources: [
    { title: 'Company raises its spending plan again', url: 'https://example.com/spending-plan', source: 'Example Wire', publishedAt: '2026-12-10T12:00:00Z', read: true },
    { title: 'Brokers trim targets on slower payback', url: 'https://example.com/targets', source: 'Example Markets', publishedAt: '2026-12-12T09:00:00Z', read: true },
    { title: 'Third-quarter results: outlook unchanged', url: 'https://example.com/results', source: 'Example Investor Relations', publishedAt: '2026-10-29T20:00:00Z', read: false },
  ],
})
