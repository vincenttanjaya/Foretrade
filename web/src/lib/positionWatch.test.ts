import { expect, test } from 'vitest'
import type { LivePosition } from './live'
import { watchedPaper, watchedReal, watchErrors, type WatchedPosition, type WatchSettings } from './positionWatch'
import type { Position } from './types'

const settings = (): WatchSettings => ({
  liquidation: { on: true, steps: [{ pct: 5, days: 3 }, { pct: 3, days: 1.5 }, { pct: 1, days: 0.5 }] },
  noStop: { on: true, minutes: 10 }, stopBeyond: { on: true }, break: { on: true, hours: 12 }, results: { on: true, days: 3 }, funding: { on: true, marginPct: 10, dayPct: 2 }, blind: { on: true },
})

test('settings are held to the server’s limits', () => {
  expect(watchErrors(settings())).toEqual({})
  const s = settings()
  s.liquidation.steps[1] = { pct: 6, days: 1 }
  s.liquidation.steps[2] = { pct: 1, days: 11 }
  s.noStop.minutes = NaN // an empty field
  s.funding.dayPct = 0
  expect(watchErrors(s)).toEqual({ step1: 'Each step has to be nearer than the one before.', step2: 'Normal days go from 0 to 10.', noStop: 'From 1 to 1440.', dayPct: 'From 0.1 to 100.' })
  const percentOnly = settings()
  percentOnly.liquidation.steps.forEach((x) => (x.days = 0))
  expect(watchErrors(percentOnly)).toEqual({})
})

test('a watched position is matched to its own card, and never real to paper', () => {
  const w = (over: Partial<WatchedPosition>) => ({ id: '', account: 'real', accountId: 'a', entryId: '', symbol: 'NVDA', contract: 'NVDAUSDT', marginMode: 'cross', side: 'long', ...over }) as WatchedPosition
  const list = [
    w({ id: 'paper', account: 'paper', accountId: '', contract: 'NVDA', marginMode: '' }),
    w({ id: 'other account', accountId: 'b' }),
    w({ id: 'short', side: 'short' }),
    w({ id: 'isolated', marginMode: 'isolated' }),
    w({ id: 'cross' }),
    w({ id: 'by hand', entryId: 'e1' }),
  ]
  const p = (over: object) => ({ id: '', accountId: 'a', venueSymbol: 'NVDAUSDT', side: 'long', marginMode: 'cross', ...over }) as LivePosition
  expect(watchedReal(list, p({}))?.id).toBe('cross')
  expect(watchedReal(list, p({ marginMode: 'isolated' }))?.id).toBe('isolated')
  expect(watchedReal(list, p({ id: 'e1' }))?.id).toBe('by hand')
  expect(watchedReal(list, p({ venueSymbol: 'TSLAUSDT' }))).toBeUndefined()
  expect(watchedPaper(list, { symbol: 'NVDA', qty: 2 } as Position)?.id).toBe('paper')
  expect(watchedPaper(list, { symbol: 'NVDA', qty: -2 } as Position)).toBeUndefined()
})
