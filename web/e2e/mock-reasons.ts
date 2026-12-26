// "My reasons" for the mock API. fixtures/reasons.json holds answers recorded from the real handlers (invented figures run
// through the Go rules), so the page is built against exact API output. mock-api.ts registers `registerReasons`.
// A user starts without reasons; POST /__e2e/reasons gives them the recorded ones.
import { randomUUID } from 'node:crypto'
import type { Reason, ReasonChoices, ReasonDraft, ReasonPage } from '../src/lib/reasons'
import type { Credits } from '../src/lib/types'
import raw from './fixtures/reasons.json' with { type: 'json' }

const recorded = raw as unknown as { open: Reason[]; closed: Reason[]; choices: Record<string, ReasonChoices> }

type Owner = { credits: Credits }
const owners = new WeakMap<Owner, Map<string, Reason>>()
const reads = new WeakMap<Reason, number>()
const mine = (s: Owner) => {
  let m = owners.get(s)
  if (!m) owners.set(s, (m = new Map()))
  return m
}

type Ctx = { s: Owner; body: any; q: URLSearchParams; id: string }
type On = (method: string, path: string, handler: (c: Ctx) => unknown, status?: number) => unknown
type Tools = { fail: (status: number, code: string, message: string) => Error; spend: (s: any, cost: number) => Credits }

const ORDER = { broken: 0, weakening: 1, unknown: 2, true: 3 }

export function registerReasons(on: On, { fail, spend }: Tools) {
  const need = (s: Owner, id: string) => {
    const r = mine(s).get(id)
    if (!r) throw fail(404, 'not_found', 'Not found.')
    return r
  }
  const open = (s: Owner, id: string) => {
    const r = need(s, id)
    if (r.closedAt) throw fail(409, 'conflict', 'This reason is closed.')
    return r
  }
  // A company without a recording is offered what Meta is, under its own symbol; what is not a company, what Bitcoin is.
  const choicesOf = (symbol: string): ReasonChoices => {
    const s = symbol.trim().toUpperCase()
    if (!s || s.startsWith('NOPE')) throw fail(404, 'not_found', 'Not found.')
    const like = recorded.choices[s] ?? recorded.choices[['ETH', 'SOL', 'HYPE'].includes(s) ? 'BTC' : 'META']
    return { ...structuredClone(like), symbol: s, name: recorded.choices[s]?.name ?? s }
  }

  on('POST', '/__e2e/reasons', ({ s }) => {
    for (const r of [...recorded.open, ...recorded.closed]) mine(s).set(r.id, structuredClone(r))
    return { ids: Object.fromEntries([...mine(s).values()].map((r) => [r.symbol, r.id])) }
  })

  on('GET', '/api/reasons', ({ s, q }): ReasonPage => {
    const all = [...mine(s).values()]
    const closed = all.filter((r) => r.closedAt)
    const live = all.filter((r) => !r.closedAt).sort((a, b) => ORDER[a.check.state] - ORDER[b.check.state])
    const record = { right: 0, partly: 0, wrong: 0, unclear: 0 }
    for (const r of closed) if (r.outcome) record[r.outcome]++
    const rows = (q.get('show') === 'closed' ? closed : live).map((r) => ({ ...r, check: { ...r.check, facts: r.check.facts.filter((f) => f.key === 'price'), answers: [], signs: [] } }))
    return { reasons: rows, open: live.length, closed: closed.length, more: false, record }
  })

  on('GET', '/api/reasons/choices', ({ s, q }): ReasonChoices => {
    const c = choicesOf(q.get('symbol') ?? '')
    if (q.get('side') === 'short') {
      const line = c.conditions[0]
      c.conditions = [{ ...line, kind: 'price_above', label: 'The price closes above', suggest: line.suggest && Math.round(line.suggest * 1.5) }, c.conditions.at(-1)!]
    }
    c.open = [...mine(s).values()].filter((r) => r.symbol === c.symbol && !r.closedAt).map((r) => ({ id: r.id, side: r.side, words: r.words, state: r.check.state }))
    return c
  })

  on('GET', '/api/reasons/:id', ({ s, id }): { reason: Reason } => {
    const r = need(s, id)
    // The words are written on the second read. UnitedHealth's always fail, so a failure and its refund can be seen.
    if (r.note?.status === 'running') {
      const n = (reads.get(r) ?? 0) + 1
      reads.set(r, n)
      if (n >= 2) {
        reads.delete(r)
        const eps = r.check.facts.find((f) => f.key === 'eps')
        if (r.symbol === 'UNH') {
          s.credits = { ...s.credits, used: s.credits.used - r.noteCost }
          r.note = { ...r.note, status: 'failed', text: 'The AI could not write this. Your credit was given back.' }
        } else r.note = { ...r.note, status: 'done', text: `${r.check.headline} ${eps?.now.text ? `Earnings per share went from ${eps.then.text} to ${eps.now.text}, ${eps.changeText}. ` : ''}The figures do not say why.` }
      }
    }
    return { reason: r }
  })

  on('POST', '/api/reasons', ({ s, body }): { reason: Reason } => {
    const d = body as ReasonDraft
    if (!d.words?.trim()) throw fail(400, 'bad_request', 'Write your reason first.')
    const c = choicesOf(d.symbol)
    const price = c.facts.find((f) => f.key === 'price')!
    const conditions = d.conditions.map((x, i) => {
      const like = c.conditions.find((k) => k.kind === x.kind)!
      if (x.kind === 'price_below' && x.value! > price.value!) throw fail(400, 'bad_request', `“The price closes below USD ${x.value}” is so already: ${price.text}.`)
      const label = x.kind === 'warning' ? `This warning appears: ${like.keys.find((k) => k.key === x.key)!.label}` : x.kind === 'date' ? `${x.date} passes` : `${like.label} ${x.value ?? ''} ${like.unit}`.trim()
      return { ...x, id: `c${i + 1}`, label, state: 'holding' as const, text: like.now ? `Now ${like.now}.` : 'In 90 days.' }
    })
    const like = recorded.open.find((r) => r.company === c.company)!
    const reason: Reason = {
      ...structuredClone(like), id: randomUUID(), symbol: c.symbol, name: c.name, side: d.side, origin: d.origin, words: d.words.trim(), savedAt: new Date().toISOString(),
      reviewOn: d.reviewOn, reviewedAt: null, due: false, note: null,
      check: { ...structuredClone(like.check), state: 'true', headline: 'No new report since you saved it, and nothing you set has happened.', why: [], newReport: false, onlyPrice: false, conditions, signs: [],
        facts: c.facts.map((f) => ({ key: f.key, label: f.label, then: f, now: f, change: f.value == null ? null : 0, changeText: f.value == null ? '' : 'no change', way: '' as const, note: '' })),
        answers: like.check.answers.map((a) => ({ ...a, now: a.then })) },
    }
    mine(s).set(reason.id, reason)
    return { reason }
  }, 201)

  on('POST', '/api/reasons/:id/review', ({ s, id, body }): { reason: Reason } => ({ reason: Object.assign(open(s, id), { reviewOn: body.reviewOn, reviewedAt: new Date().toISOString(), due: false }) }))
  on('POST', '/api/reasons/:id/close', ({ s, id, body }): { reason: Reason } => ({
    reason: Object.assign(open(s, id), { closedAt: new Date().toISOString(), outcome: body.outcome, happened: String(body.happened ?? '').trim(), due: false }),
  }))
  on('POST', '/api/reasons/:id/note', ({ s, id }): { reason: Reason; credits: Credits } => {
    const r = need(s, id)
    const credits = spend(s, r.noteCost)
    r.note = { status: 'running', text: '', at: new Date().toISOString() }
    return { reason: r, credits }
  }, 202)
  on('DELETE', '/api/reasons/:id', ({ s, id }) => void mine(s).delete(need(s, id).id), 204)
}
