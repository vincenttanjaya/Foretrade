import { act, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { OrderCost as Cost } from '../../lib/orderCost'
import { OrderCost } from './OrderCost'

const known: Cost = {
  symbol: 'NVDA', side: 'buy', notional: 1000, leverage: 10, venue: 'PopDEX', contract: 'NVDAUSDT', reason: '',
  book: { bid: 99.9, ask: 100.1, mid: 100, spreadUsd: 0.2, spreadPct: 0.2, asOf: '2026-10-06T15:00:00Z', ageSeconds: 2 },
  fits: true, fitsUsd: 0, truncated: false, entry: { avg: 100.15, slippagePct: 0.15, slippageUsd: 1.5, levels: 2 }, feeRatePct: 0.032, feeEstimated: false, feeUsd: 0.32,
  roundTrip: { usd: 3.64, pct: 0.364, feesUsd: 0.64, margin: 100.15, ofMarginPct: 3.63, breakEvenPct: 0.365 }, smallestUsd: null,
}
let answer: Partial<Cost> | number
const calls: string[] = []
beforeEach(() => {
  vi.useFakeTimers()
  answer = {}
  calls.length = 0
  vi.stubGlobal('fetch', async (input: string) => {
    calls.push(new URL(input).search)
    return typeof answer === 'number' ? Response.json({ error: { code: 'x', message: 'Try later.' } }, { status: answer }) : Response.json({ ...known, ...answer })
  })
})
afterEach(() => vi.useRealTimers())
const pass = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms))
const box = () => screen.getByRole('region', { name: 'Cost on the real order book' })
const value = (label: string) => within(box()).getByText(label, { selector: 'dt' }).nextSibling!.textContent
const ticket = (over = {}) => <OrderCost symbol="NVDA" side="buy" notional={1000} leverage={10} {...over} />

describe('OrderCost', () => {
  it('prices the order, says how old the book is, and tells real from paper', async () => {
    const { rerender } = render(ticket({ notional: 1 }))
    rerender(ticket()) // typing on: one request, for what stands at the end
    await pass(500)
    expect(calls).toEqual(['?symbol=NVDA&side=buy&notional=1000&leverage=10'])
    expect(box()).toHaveTextContent('In and straight out again: $3.64, or 3.63% of your margin at 10×.')
    expect(value('Spread')).toBe('$0.2 (0.20%)')
    expect(value('Average fill')).toBe('$100.15')
    expect(value('Slippage from mid')).toBe('$1.50 (0.15%)')
    expect(value('Fee')).toBe('$0.32 (0.032%)')
    expect(value('To break even')).toBe('0.36% up')
    expect(box()).toHaveTextContent('Order book just now')
    expect(box()).toHaveTextContent('Your paper order fills by its own simple model')
    await pass(10_000)
    expect(box()).toHaveTextContent('Order book 12 s ago')
    await pass(6_000)
    expect(calls).toHaveLength(2)
  })

  it('says how much of a size fits, and prices nothing', async () => {
    answer = { fits: false, fitsUsd: 400, entry: null, feeUsd: null, roundTrip: null, reason: 'too thin' }
    const { rerender } = render(ticket())
    await pass(500)
    expect(box()).toHaveTextContent('Too big for this order book: only $400 of it fits.')
    expect(value('Average fill')).toBe('Unknown')
    expect(value('In and out')).toBe('Unknown')
    answer = { ...answer, truncated: true }
    rerender(ticket({ notional: 2000 }))
    await pass(500)
    expect(box()).toHaveTextContent('the best prices we can read hold $400 of it')
  })

  it('without a book everything is unknown, never zero', async () => {
    answer = { book: null, fits: null, entry: null, feeRatePct: null, feeUsd: null, roundTrip: null, reason: 'PopDEX’s order book can’t be read right now, so the cost is unknown.' }
    render(ticket())
    await pass(500)
    expect(box()).toHaveTextContent('can’t be read right now, so the cost is unknown.')
    expect(box()).not.toHaveTextContent('$0')
  })

  it('a refused request is unknown too', async () => {
    answer = 500
    render(ticket())
    expect(box()).toHaveTextContent('Reading the order book…')
    await pass(500)
    expect(box()).toHaveTextContent('Unknown: the cost couldn’t be read.')
  })

  it('an order that only closes has no way back to price', async () => {
    render(ticket({ leaving: true }))
    await pass(500)
    expect(value('Fee')).toBe('$0.32 (0.032%)')
    expect(box()).not.toHaveTextContent('break even')
    expect(box()).not.toHaveTextContent('straight out')
  })
})
