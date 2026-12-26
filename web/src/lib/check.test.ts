import { afterEach, describe, expect, it, vi } from 'vitest'
import { strategy } from '../test/fixtures'
import { strategyCheck } from '../test/check'
import { checkRun, luckLine } from './check'

describe('luckLine', () => {
  it('puts everything between the lowest and the highest value, nothing outside', () => {
    expect(luckLine(-20, 60, 20, 40)).toEqual({ low: 0, high: 100, median: 50, result: 75, zero: 25 })
    expect(luckLine(10, 20, 15, 100)).toEqual({ low: 10, high: 20, median: 15, result: 100, zero: 0 })
    expect(luckLine(-50, -10, -30, -100)).toMatchObject({ result: 0, zero: 100 })
  })
  it('survives a run whose random dates all end the same', () => {
    expect(luckLine(0, 0, 0, 0)).toEqual({ low: 0, high: 0, median: 0, result: 0, zero: 0 })
  })
})

describe('checkRun', () => {
  afterEach(() => vi.unstubAllGlobals())
  it('asks about the run on screen, and sends exchange rules only when there are some', async () => {
    const sent: unknown[] = []
    vi.stubGlobal('fetch', async (_: string, init: RequestInit) => {
      sent.push(JSON.parse(String(init.body)))
      return new Response(JSON.stringify({ check: strategyCheck() }))
    })
    const { spec } = strategy()
    expect((await checkRun(spec, 1_790_000_000, null)).verdict).toBe('luck')
    await checkRun(spec, undefined, { leverage: 5 })
    expect(sent).toEqual([{ spec, endT: 1_790_000_000 }, { spec, perp: { leverage: 5 } }])
  })
})
