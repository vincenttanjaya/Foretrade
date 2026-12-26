import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { registerPractice } from '../../../e2e/mock-practice'
import type { Round } from '../../lib/practice'
import { charts } from '../../test/chart'
import { currentPath, renderPage, stubSession } from '../../test/utils'
import { markersFor } from './PracticeChart'
import { PracticePage } from './PracticePage'
import { verdict } from './Score'

// The mock API's rounds answer `fetch`, so the page reads the contract's own shapes.
const calls: string[] = []
let hold: Promise<void> | null = null // a step waits for it
beforeEach(() => {
  calls.length = 0
  hold = null
  const session = {}
  const routes: { method: string; re: RegExp; handler: (c: { s: object; body: unknown; q: URLSearchParams; id: string }) => unknown }[] = []
  class Refused extends Error {
    constructor(readonly status: number, readonly code: string, message: string) {
      super(message)
    }
  }
  registerPractice((method, path, handler) => routes.push({ method, re: new RegExp(`^${path.replace(':id', '([^/]+)')}$`), handler }), (...e) => new Refused(...e))
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const url = new URL(input)
    const method = init.method ?? 'GET'
    const route = routes.find((r) => r.method === method && r.re.test(url.pathname))
    if (!route) return Response.json({ error: { code: 'not_found', message: 'Not found.' } }, { status: 404 })
    const body = init.body ? JSON.parse(String(init.body)) : undefined
    calls.push(`${method} ${url.pathname.replace(/[\w-]{36}/, ':id')}${body?.action ? ` ${body.action}` : ''}`)
    if (body?.action && hold) await hold
    try {
      return Response.json(structuredClone(route.handler({ s: session, body, q: url.searchParams, id: route.re.exec(url.pathname)?.[1] ?? '' })))
    } catch (e) {
      const { status, code, message } = e as Refused
      return Response.json({ error: { code, message } }, { status })
    }
  })
  stubSession()
})

const open = async () => {
  const view = renderPage(<PracticePage />, { route: '/practice', path: '/practice/:id?' })
  await view.user.click(await screen.findByRole('button', { name: 'Start a round' }))
  await screen.findByRole('group', { name: 'Your move' })
  return view
}
const move = (name: string) => within(screen.getByRole('group', { name: 'Your move' })).getByRole('button', { name })
const steps = () => calls.filter((c) => c.includes('/steps'))

describe('a round', () => {
  it('adds one bar a step to the chart and never redraws the ones before', async () => {
    const { user } = await open()
    const candles = charts.at(-1)!.series.find((s) => s.type === 'Candlestick')!
    expect(candles.setData).toHaveBeenCalledTimes(1)
    expect(candles.setData.mock.calls[0][0]).toHaveLength(100)
    await user.click(move('Next bar'))
    await waitFor(() => expect(candles.update).toHaveBeenCalledTimes(1))
    expect(candles.setData).toHaveBeenCalledTimes(1)
    expect(screen.getByRole('img', { name: /^Price chart, 101 bars\. Now on bar 1 of 60/ })).toBeInTheDocument()
  })

  it('sends one step for two taps', async () => {
    await open()
    let go = () => {}
    hold = new Promise((r) => (go = r))
    fireEvent.click(move('Next bar'))
    fireEvent.keyDown(document.body, { key: ' ' })
    fireEvent.keyDown(document.body, { key: 'b' })
    await act(async () => go())
    await waitFor(() => expect(screen.getByRole('img', { name: /on bar 1 of 60/ })).toBeInTheDocument())
    expect(steps()).toEqual(['POST /api/practice/rounds/:id/steps next'])
  })

  it('says why an order cannot be placed, without asking the API', async () => {
    const { user } = await open()
    await user.clear(screen.getByLabelText('Stop, away'))
    expect(screen.getAllByText('A size from your risk needs a stop.')).toHaveLength(2)
    await user.click(move('Buy'))
    expect(screen.getByRole('alert')).toHaveTextContent('A size from your risk needs a stop.')
    expect(steps()).toEqual([])
  })

  it('says when the account is gone before the stop', async () => {
    const { user } = await open()
    fireEvent.change(screen.getByLabelText(/^Leverage/), { target: { value: '20' } })
    await user.click(screen.getByRole('button', { name: 'Margin' }))
    for (const [label, value] of [['Margin', '100'], ['Stop, away', '10']]) {
      await user.clear(screen.getByRole('textbox', { name: label }))
      await user.type(screen.getByRole('textbox', { name: label }), value)
    }
    expect(screen.getAllByText(/before the stop at .* it would not protect you/)).toHaveLength(2)
    expect(screen.queryByText(/which costs about/)).toBeNull()
  })

  it('warns before a stop is moved further away, and saves both levels', async () => {
    const { user } = await open()
    await user.click(move('Sell'))
    await screen.findByRole('heading', { name: 'Short 3×' })
    const stop = screen.getByLabelText('Stop')
    expect(stop).toHaveValue('105')
    await user.clear(stop)
    await user.type(stop, '110')
    expect(screen.getByText(/more room to lose/)).toBeInTheDocument()
    await user.clear(stop)
    await user.type(stop, '103')
    expect(screen.queryByText(/more room to lose/)).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Stop and target saved.')).toBeInTheDocument()
    expect(move('Buy')).toBeDisabled()
  })

  it('ends on the score, which stays at its own address', async () => {
    const { user } = await open()
    await user.click(screen.getByRole('button', { name: 'End early' }))
    await user.click(screen.getByRole('button', { name: 'End round' }))
    expect(await screen.findByRole('heading', { level: 1, name: /NVIDIA/ })).toBeInTheDocument()
    expect(currentPath()).toMatch(/^\/practice\/[\w-]{36}$/)
    expect(screen.getByText(/^You did not trade\./)).toBeInTheDocument()
    expect(screen.getByText('The faint bars are what came after you ended the round.')).toBeInTheDocument()
  })
})

it('says a round that does not exist cannot be shown', async () => {
  renderPage(<PracticePage />, { route: '/practice/00000000-0000-4000-8000-000000000000', path: '/practice/:id?' })
  expect(await screen.findByText('This did not load')).toBeInTheDocument()
})

it('names what closed a trade, and shares an arrow within a bar', () => {
  const fill = { usd: 1, fee: 0, pnl: null, price: 1 }
  const marks = markersFor([{ ...fill, bar: 3, side: 'buy', kind: 'open' }, { ...fill, bar: 3, side: 'buy', kind: 'add' }, { ...fill, bar: 5, side: 'sell', kind: 'stop' }, { ...fill, bar: 5, side: 'sell', kind: 'open' }], { up: 'g', down: 'r' })
  expect(marks.map((m) => [m.text, m.position])).toEqual([['Buy', 'belowBar'], ['Stop, Sell', 'aboveBar']])
})

it('puts the result against holding and against no leverage', () => {
  const r = (returnPct: number, holdPct: number, onePct: number) => ({ result: { trades: [{}], returnPct, holdPct, onePct } }) as unknown as Round
  expect(verdict(r(5, 2, 7))).toBe('You made +5.0%: better than holding it without leverage (+2.0%), and worse than your own trades at 1× (+7.0%).')
  expect(verdict(r(5, 5.01, 5))).toContain('the same as holding')
  expect(verdict(r(-5, 1, -1))).toMatch(/^You lost 5\.0%: worse than holding/)
})
