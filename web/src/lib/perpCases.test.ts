import { describe, expect, it } from 'vitest'
import { previewOrder } from './perp'
import cases from './perp-cases.json'
import type { PerpRules, Portfolio, Side } from './types'

/** The table is written and checked by the server's own preview (api/internal/paper/ticket_cases_test.go). */
describe('the ticket shows the margin and liquidation the server works out', () => {
  const near = (got: number | null, want: number | null) =>
    want == null ? expect(got).toBeNull() : (expect(got).not.toBeNull(), expect(Math.abs(got! - want) / Math.max(1, Math.abs(want))).toBeLessThan(1e-8))
  it.each(cases.cases.map((c, i) => [i, c.order.side, c.order.symbol, c] as const))('case %i: %s %s', (_, side, symbol, c) => {
    const got = previewOrder(c.portfolio as unknown as Portfolio, cases.rules as unknown as PerpRules, { ...c.order, symbol, side: side as Side })!
    near(got.qty, c.want.qty)
    near(got.margin, c.want.margin)
    near(got.fee, c.want.fee)
    near(got.ratioPct, c.want.ratioPct)
    near(got.liquidationPrice, c.want.liquidation)
    expect(got.fits).toBe(c.want.fits)
  })
})
