import { describe, expect, it } from 'vitest'
import { boardRow as row } from '../test/board'
import { daysAway, filterRows, firstOrder, NO_FILTER, sortRows, untilChange } from './board'
import { fmtAge, fmtSmallPct } from './orderCost'

const names = (rows: { symbol: string }[]) => rows.map((r) => r.symbol).join(' ')

describe('board', () => {
  it('sorts by any column and keeps the unknown last both ways', () => {
    const rows = [row({ symbol: 'B', volumeUsd: null }), row({ symbol: 'C', volumeUsd: 1 }), row({ symbol: 'A', volumeUsd: null }), row({ symbol: 'D', volumeUsd: 9 }), row({ symbol: 'E', volumeUsd: 0 })]
    expect(names(sortRows(rows, 'volume', 'high'))).toBe('D C E A B')
    expect(names(sortRows(rows, 'volume', 'low'))).toBe('E C D A B')
    expect(names(sortRows(rows, 'name', firstOrder('name')))).toBe('A B C D E')
  })

  it('measures room in normal days, and not at all without both numbers', () => {
    expect(daysAway(row({ liquidationPct: 4.2, normalDayPct: 2.1 }))).toBe(2)
    expect(daysAway(row({ liquidationPct: 4.2, normalDayPct: null }))).toBeNull()
    expect(daysAway(row({ liquidationPct: null }))).toBeNull()
    expect(daysAway(row({ normalDayPct: 0 }))).toBeNull()
  })

  it('filters by region, exchange, hours, own and words', () => {
    const rows = [
      row({ symbol: 'NVDA', name: 'Nvidia', watched: true, session: 'open' }),
      row({ symbol: 'NVDA@BINANCE', name: 'Nvidia', venue: 'binance-futures' }),
      row({ symbol: 'SMSN', name: 'Samsung Electronics', region: 'asia', session: 'unknown', real: true }),
      row({ symbol: 'LYTE', name: 'LYTE (unconfirmed)', region: '', paper: true }),
    ]
    const left = (f: object) => names(filterRows(rows, { ...NO_FILTER, ...f }))
    expect(left({})).toBe('NVDA NVDA@BINANCE SMSN LYTE')
    expect(left({ region: 'asia' })).toBe('SMSN')
    expect(left({ venue: 'binance-futures' })).toBe('NVDA@BINANCE')
    expect(left({ open: true })).toBe('NVDA') // unknown hours are not open
    expect(left({ mine: true })).toBe('NVDA SMSN LYTE')
    expect(left({ q: ' nvidia  binance ' })).toBe('NVDA@BINANCE')
    expect(left({ q: 'samsung', region: 'us' })).toBe('')
  })

  it('says when the stock market changes', () => {
    const now = Date.parse('2026-10-06T12:00:00Z')
    const at = (session: 'open' | 'closed' | 'unknown', changesAt: string | null) => untilChange(row({ session, changesAt }), now)
    expect(at('open', '2026-10-06T12:40:00Z')).toBe('closes in 40 min')
    expect(at('closed', '2026-10-06T15:00:00Z')).toBe('opens in 3 h')
    expect(at('closed', '2026-10-09T12:00:00Z')).toBe('opens in 3 days')
    expect(at('closed', null)).toBe('')
    expect(at('unknown', '2026-10-06T15:00:00Z')).toBe('')
  })
})

it('writes small shares and ages', () => {
  expect([0, 0.0001, 0.004, 0.15, 12.34, -0.2].map(fmtSmallPct)).toEqual(['0.00%', '<0.001%', '0.004%', '0.15%', '12.3%', '-0.20%'])
  expect([0, 12.7, 90, 7200].map(fmtAge)).toEqual(['just now', '12 s ago', '2 min ago', '2 h ago'])
})
