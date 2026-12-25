// The mock's "My rules": enough of the contract that the browser tests can trust a refusal.
import { afterAll, beforeAll, expect, it } from 'vitest'
import { request, type IncomingMessage, type Server } from 'node:http'
import { DEMO, startMockApi } from './mock-api'
import type { OrderCheck, PlanToday, Rule, RuleSettings, SizeAnswer } from '../src/lib/plan'

let server: Server
let base = ''
beforeAll(async () => {
  server = await startMockApi(0)
  const at = server.address()
  if (!at || typeof at === 'string') throw new Error('no address')
  base = `http://127.0.0.1:${at.port}`
})
afterAll(() => new Promise<void>((done) => void server.close(() => done())))

/** One call to this file's own loopback listener (as in mock-api.test.ts: `fetch` is stubbed in unit tests). */
const send = (method: string, path: string, body?: unknown, cookie = '') =>
  new Promise<{ res: IncomingMessage; text: string }>((resolve, reject) => {
    const req = request(base + path, { agent: false, method, headers: { cookie, 'content-type': 'application/json' } }, (res) => {
      let text = ''
      res.setEncoding('utf8').on('data', (x: string) => (text += x)).on('end', () => resolve({ res, text }))
    })
    req.on('error', reject).end(body === undefined ? undefined : JSON.stringify(body))
  })

async function session() {
  const login = await send('POST', '/api/auth/login', DEMO)
  const cookie = login.res.headers['set-cookie']![0].split(';')[0]
  return async <T>(method: string, path: string, body?: unknown) => {
    const { res, text } = await send(method, path, body, cookie)
    const out = JSON.parse(text) as T & { error?: { code: string; message: string } }
    return { status: res.statusCode, code: out.error?.code, message: out.error?.message, body: out as T }
  }
}
const rule = (key: Rule['key'], mode: Rule['mode'], value: number): Rule => ({ key, mode, value, unit: 'pct', losses: 0 })

it('starts with no rules, holds orders to the ones saved, and lets a reduction through', async () => {
  const call = await session()
  expect((await call<RuleSettings>('GET', '/api/plan/rules')).body).toMatchObject({ timeZone: '', rules: [], pending: [] })
  expect((await call('POST', '/api/orders', { symbol: 'NVDA', side: 'buy', notional: 1000 })).status).toBe(200)

  await call('PUT', '/api/plan/rules', { timeZone: 'Asia/Jakarta', rules: [rule('stopRequired', 'remind', 0), rule('totalLeverage', 'stop', 0.5)] })
  const bare = { symbol: 'SOL', side: 'buy', notional: 1000 }
  expect(await call('POST', '/api/orders', bare)).toMatchObject({ status: 409, code: 'rule_reminder' })
  expect((await call('POST', '/api/orders', { ...bare, accept: ['stopRequired'] })).status).toBe(200)
  expect(await call('POST', '/api/orders', { symbol: 'SOL', side: 'buy', notional: 90_000, accept: ['stopRequired', 'totalLeverage'] })).toMatchObject({ status: 409, code: 'rule_blocked' })
  expect((await call('POST', '/api/portfolio/close', { symbol: 'SOL' })).status).toBe(200)
  const past = await call<{ overrides: unknown[] }>('GET', '/api/plan/overrides')
  expect(past.body.overrides).toMatchObject([{ symbol: 'SOL', key: 'stopRequired', ticked: true }])
})

it('a looser rule waits for tomorrow, a tighter one does not', async () => {
  const call = await session()
  const save = async (...rules: Rule[]) => (await call<RuleSettings>('PUT', '/api/plan/rules', { timeZone: 'UTC', rules })).body
  await save(rule('dayLoss', 'stop', 3))
  expect(await save(rule('dayLoss', 'stop', 9))).toMatchObject({ rules: [{ value: 3 }], pending: [{ key: 'dayLoss', rule: { value: 9 } }] })
  expect(await save()).toMatchObject({ rules: [{ value: 3 }], pending: [{ key: 'dayLoss', rule: null }] })
  expect(await save(rule('dayLoss', 'stop', 1))).toMatchObject({ rules: [{ value: 1 }], pending: [] })
  await call('POST', '/__e2e/plan', { dayLoss: 5000 })
  expect((await call<PlanToday>('GET', '/api/plan/today')).body.day).toMatchObject({ pnl: -5000, hit: true, mode: 'stop' })
  expect((await call<OrderCheck>('POST', '/api/plan/check', { symbol: 'NVDA', side: 'buy', notional: 100 })).body.level).toBe('blocked')
})

it('sizes to the risk, and says when liquidation comes first', async () => {
  const call = await session()
  const none = await call<SizeAnswer>('POST', '/api/plan/size', { symbol: 'NVDA', side: 'buy', riskPct: 1 })
  expect(none.body).toMatchObject({ size: null, stops: [{ ranges: 1 }, { ranges: 1.5 }, { ranges: 2 }] })
  const { entry } = none.body
  const at20 = await call<SizeAnswer>('POST', '/api/plan/size', { symbol: 'NVDA', side: 'buy', riskPct: 1, equity: 2500, leverage: 20, stopLoss: entry * 0.94, margin: 'isolated' })
  expect(at20.body.size).toMatchObject({ riskUsd: 25, liquidated: true })
  expect(at20.body.size!.warning).toMatch(/^At 20× a [\d.]+% fall ends this position\. Your stop is 6% away, so it would be liquidated first\.$/)
  expect(await call('POST', '/api/plan/size', { symbol: 'NVDA', side: 'buy', riskPct: 1, stopLoss: entry * 1.1 })).toMatchObject({ status: 400 })
})
