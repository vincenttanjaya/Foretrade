// The mock's exits and staged entries against the API's own hand-worked numbers (api/internal/paper/staged_test.go, exits_test.go).
import { afterAll, beforeAll, beforeEach, describe, expect, it } from 'vitest'
import type { Portfolio } from '../src/lib/types'
import type { StagedPreview } from '../src/lib/exits'
import { DEMO, startMockApi } from './mock-api'

const http = fetch // the real one: the test setup stubs it before each test
let base = '', cookie = '', close: () => void
beforeAll(async () => {
  const server = await startMockApi(0)
  base = `http://127.0.0.1:${(server.address() as { port: number }).port}`
  close = () => void server.close()
})
afterAll(() => close())

async function send<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await http(base + path, { method, headers: { 'Content-Type': 'application/json', cookie, origin: 'http://localhost:4180' }, body: body === undefined ? undefined : JSON.stringify(body) })
  if (path === '/api/auth/login') cookie = res.headers.get('set-cookie')!.split(';')[0]
  const text = await res.text()
  if (!res.ok) throw new Error(`${res.status} ${JSON.parse(text).error.message}`)
  return (text ? JSON.parse(text) : undefined) as T
}
type Book = { portfolio: Portfolio }
beforeEach(async () => {
  await send('POST', '/api/auth/login', DEMO)
  await send('POST', '/api/portfolio/reset', {})
})

describe('the mock’s exits', () => {
  it('closes a part once per proposal id, never past flat', async () => {
    await send('POST', '/api/orders', { symbol: 'SOL', side: 'sell', notional: 3000 })
    const id = '11111111-1111-4111-8111-111111111111'
    const { portfolio: p } = await send<Book>('POST', '/api/portfolio/close', { symbol: 'SOL', pct: 25, proposalId: id })
    expect(p.positions[0].qty).toBeCloseTo((-3000 / (150 * 0.9998)) * 0.75, 6)
    await expect(send('POST', '/api/portfolio/close', { symbol: 'SOL', pct: 25, proposalId: id })).rejects.toThrow('409 This proposal was already filled.')
    expect((await send<Book>('POST', '/api/portfolio/close', { symbol: 'SOL', qty: 1000 })).portfolio.positions).toEqual([])
  })

  it('works a ladder down, moves the stop to break-even and resizes after a partial close', async () => {
    await send('POST', '/api/orders', { symbol: 'SOL', side: 'buy', qty: 10, stopLoss: 140, exits: { targets: [{ r: 1, sharePct: 50 }, { price: 170, sharePct: 25 }], breakEven: true } })
    const look = (price: number) => send<Book>('POST', '/__e2e/look', { symbol: 'SOL', price }).then((r) => r.portfolio.positions[0])
    let pos = await look(161)
    expect(pos.qty).toBeCloseTo(5, 9)
    expect(pos.exits!.targets[0].fillPrice).toBeCloseTo(161 * 0.9998, 9)
    expect(pos.stopLoss).toBeCloseTo(150.03 * 1.001 / (0.9998 * 0.999), 6)
    expect(pos.exits).toMatchObject({ breakEven: { done: true }, stopKind: 'break_even' })
    expect(pos.exits!.targets[1].qty).toBeCloseTo(2.5, 9)
    pos = (await send<Book>('POST', '/api/portfolio/close', { symbol: 'SOL', pct: 50 })).portfolio.positions[0]
    expect(pos.exits!.targets[1].qty).toBeCloseTo(1.25, 9)
  })

  it('refuses what the API refuses, in its words', async () => {
    await send('POST', '/api/orders', { symbol: 'SOL', side: 'buy', qty: 10 })
    const put = (body: object) => send('PUT', '/api/portfolio/positions/SOL/exits', body)
    await expect(put({ targets: [{ r: 1, sharePct: 50 }] })).rejects.toThrow('400 A target in R needs a stop')
    await expect(put({ targets: [{ price: 149, sharePct: 50 }] })).rejects.toThrow('every target must be above the price')
    await expect(put({ targets: [{ price: 150.1, sharePct: 50 }], breakEven: true })).rejects.toThrow('is not past your break-even')
    await expect(put({ expectQty: 9 })).rejects.toThrow('409')
    await expect(send('PUT', '/api/portfolio/positions/BTC/exits', {})).rejects.toThrow('404')
  })
})

describe('the mock’s staged entries', () => {
  const plan = { symbol: 'SOL', side: 'buy', now: true, to: 120, steps: 4, notional: 40_000, stopLoss: 110 }

  it('previews without placing, then places the first at market and the rest as one group', async () => {
    const { preview: v } = await send<{ preview: StagedPreview }>('POST', '/api/alerts/staged/preview', plan)
    expect(v.steps.map((s) => s.price)).toEqual([150, 140, 130, 120])
    const qty = [150, 140, 130, 120].reduce((a, p) => a + 10_000 / (p * 1.0002), 0)
    expect(v.steps[3].qty).toBeCloseTo(qty, 6)
    expect(v.steps[3].avgPrice).toBeCloseTo(40_000 / qty, 6)
    expect(v.stopPnl).toBeLessThan(0)
    expect((await send<{ alerts: unknown[] }>('GET', '/api/alerts?status=active')).alerts).toEqual([])
    const placed = await send<{ trade: unknown; alerts: { group: { id: string; step: number } }[] }>('POST', '/api/alerts/staged', plan)
    expect(placed.trade).toMatchObject({ note: 'Step 1 of 4' })
    expect(placed.alerts.map((a) => a.group.step)).toEqual([2, 3, 4])
    await send('DELETE', `/api/alerts/groups/${placed.alerts[0].group.id}`)
    await expect(send('DELETE', `/api/alerts/groups/${placed.alerts[0].group.id}`)).rejects.toThrow('409 None of these orders is still working.')
  })

  it('says when a later step comes after liquidation', async () => {
    await send('POST', '/api/portfolio/reset', { mode: 'perp' })
    const { preview: v } = await send<{ preview: StagedPreview }>('POST', '/api/alerts/staged/preview', { ...plan, stopLoss: undefined, to: 75, notional: 900_000, leverage: 50 })
    expect(v.steps.map((s) => s.status)).toContain('liquidated')
    expect(v.warnings[0]).toMatch(/^Your account would be liquidated at about \$[\d,.]+, before step \d at/)
  })
})
