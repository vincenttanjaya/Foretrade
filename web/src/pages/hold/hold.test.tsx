import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { registerHold } from '../../../e2e/mock-hold'
import { currentPath, renderPage, stubSession } from '../../test/utils'
import { HoldCheck } from './HoldCheck'
import { HoldPage } from './HoldPage'
import { holdTicket } from './ticket'

// The mock API's planner answers `fetch`, so the page reads the contract's own shapes.
const calls: string[] = []
beforeEach(() => {
  calls.length = 0
  const routes = new Map<string, (c: { q: URLSearchParams }) => unknown>()
  class Refused extends Error {
    constructor(readonly status: number, readonly code: string, message: string) {
      super(message)
    }
  }
  registerHold((_, path, handler) => routes.set(path, handler), [{ symbol: 'NVDA', name: 'NVIDIA', price: 180 }], (...e) => new Refused(...e))
  vi.stubGlobal('fetch', async (input: string) => {
    const url = new URL(input)
    calls.push(url.pathname + url.search)
    try {
      return Response.json(routes.get(url.pathname)!({ q: url.searchParams }))
    } catch (e) {
      const { status, code, message } = e as Refused
      return Response.json({ error: { code, message } }, { status })
    }
  })
  stubSession()
})

describe('HoldPage', () => {
  it('asks nothing until there is a stock, then answers first', async () => {
    const { user } = renderPage(<HoldPage />, { route: '/hold' })
    await user.click(await screen.findByRole('button', { name: 'ADBE' }))
    expect(await screen.findByText(/^At 20× isolated, \d+% of past 60-day holds of ADBE/)).toBeVisible()
    expect(calls).toEqual(['/api/hold/plan?symbol=ADBE&side=long&days=60&money=1000&leverage=20&mode=isolated&steps=4'])
    await waitFor(() => expect(currentPath()).toBe('/hold?symbol=ADBE'))
    expect(screen.queryByRole('link', { name: /^Use this plan/ })).toBeNull() // no market here
  })

  it('sends a slider’s resting place only, and drops the old stock’s prices with the old stock', async () => {
    const { user } = renderPage(<HoldPage />, { route: '/hold?symbol=NVDA&target=260&wrong=150' })
    await screen.findByText(/^At 20× isolated/)
    const slider = screen.getByRole('slider', { name: 'Leverage setting' })
    for (const v of [15, 10, 5]) fireEvent.change(slider, { target: { value: v } })
    await screen.findByText(/^At 5× isolated/)
    expect(calls).toHaveLength(2)
    const field = screen.getByLabelText('Stock')
    await user.clear(field)
    await user.type(field, 'adbe{Enter}')
    await screen.findByText(/holds of ADBE/)
    expect(calls.at(-1)).not.toMatch(/target|wrong/)
  })

  it('keeps the last answer behind an error and says what to change', async () => {
    renderPage(<HoldPage />, { route: '/hold?symbol=NVDA' })
    await screen.findByText(/^At 20× isolated/)
    fireEvent.change(screen.getByLabelText('Price that proves you right'), { target: { value: '100' } })
    expect(await screen.findByRole('alert')).toHaveTextContent('must be above today')
    expect(screen.getByText(/^At 20× isolated/)).toBeVisible()
  })
})

describe('HoldCheck', () => {
  const show = (size?: number) => render(<MemoryRouter><HoldCheck symbol="NVDA" leverage={20} size={size} /></MemoryRouter>)

  it('names dollars for a position of a known size only', async () => {
    const { unmount } = show(40_000)
    expect(await screen.findByText(/^At 20× isolated.*With \$17,048 more behind it/)).toBeVisible()
    expect(screen.getByRole('link')).toHaveAttribute('href', '/hold?symbol=NVDA&money=2000')
    unmount()
    show()
    expect(await screen.findByText(/^At 20× isolated.*At an effective [\d.]+×: \d+%\.$/)).toBeVisible()
  })

  it('stays out of the way when there is no answer', async () => {
    const { container } = render(<MemoryRouter><HoldCheck symbol="NOPE" leverage={20} /></MemoryRouter>)
    await waitFor(() => expect(calls).toHaveLength(1))
    await act(async () => {})
    expect(container).toBeEmptyDOMElement()
  })
})

it('fills the ticket by the account’s rules: the position on perp rules, its margin on standard ones', () => {
  const h = { side: 'buy' as const, notional: 20_000, leverage: 4, stop: 137.12345, take: null, limit: null }
  expect(holdTicket(h, true)).toMatchObject({ amount: '20000', leverage: 1, perpLeverage: 4, take: '', source: 'hold' })
  expect(holdTicket(h, false)).toMatchObject({ amount: '6666.66', leverage: 3 }) // 3× is the nearest step not above 4×
  expect(holdTicket({ ...h, limit: 170 }, false)).toMatchObject({ amount: '20000', leverage: 1, limit: '170' })
})
