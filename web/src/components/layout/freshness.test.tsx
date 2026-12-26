import { act, render, renderHook, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as assets from '../../lib/assets'
import { OldPrices, useVisits } from './freshness'

const MIN = 60_000
let hidden = false
const turn = (to: boolean) =>
  act(() => {
    hidden = to
    document.dispatchEvent(new Event('visibilitychange'))
  })

beforeEach(() => {
  vi.useFakeTimers()
  hidden = false
  vi.spyOn(document, 'hidden', 'get').mockImplementation(() => hidden)
})
afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('old prices', () => {
  const readAt = (ms: number | null) => vi.spyOn(assets, 'useAssetsIfAny').mockReturnValue({ assets: [], bySymbol: {}, answeredWith: null, readAt: ms })

  it.each([
    [44_000, null],
    [50_000, 'a minute'],
    [12 * MIN, '12 min'],
    [3 * 60 * MIN, '3 h'],
    [50 * 60 * MIN, '2 days'],
  ])('read %d ms ago are called old: %s', (age, text) => {
    readAt(Date.now() - age)
    render(<OldPrices onRefresh={() => {}} />)
    if (text) expect(screen.getByRole('status')).toHaveTextContent(`Prices are ${text} old.`)
    else expect(screen.queryByRole('status')).toBeNull()
  })

  it('are called old at once when the app comes back, not at the next tick', () => {
    readAt(Date.now())
    render(<OldPrices onRefresh={() => {}} />)
    turn(true)
    act(() => void vi.advanceTimersByTime(60 * MIN))
    expect(screen.queryByRole('status')).toBeNull()
    turn(false)
    expect(screen.getByRole('status')).toHaveTextContent('60 min old')
  })

  it('say nothing before the first answer: there is no price on screen yet', () => {
    readAt(null)
    render(<OldPrices onRefresh={() => {}} />)
    expect(screen.queryByRole('status')).toBeNull()
  })
})

describe('coming back', () => {
  const away = (path: string, ms: number, before = () => {}) => {
    const { result } = renderHook(() => useVisits(path))
    before()
    turn(true)
    act(() => void vi.advanceTimersByTime(ms))
    turn(false)
    return result.current.visit
  }
  it('after half an hour starts the page over', () => expect(away('/today', 31 * MIN)).toBe(1))
  it('after a moment leaves it', () => expect(away('/today', 5 * MIN)).toBe(0))
  it('leaves a conversation', () => expect(away('/chat/c1', 90 * MIN)).toBe(0))
  it('leaves a page with something typed on it', () => expect(away('/journal', 90 * MIN, () => document.body.dispatchEvent(new Event('input', { bubbles: true })))).toBe(0))
})
