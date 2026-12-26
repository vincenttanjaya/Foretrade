import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { registerRisk } from '../../../e2e/mock-risk'
import type { LiveAccount } from '../../lib/live'
import { asked, readRisk, RISK_BLANK, riskPath, writeRisk, type RiskPast, type RiskSummary } from '../../lib/risk'
import type { Portfolio } from '../../lib/types'
import { currentPath, renderPage, stubSession } from '../../test/utils'
import { RiskPage } from './RiskPage'
import { collateral, ending, liquidated, room, when } from './words'

// The mock API's routes answer `fetch`, so the page reads the contract's own shapes.
const calls: string[] = []
let paper: Partial<Portfolio>
let real: Partial<LiveAccount>[]
beforeEach(() => {
  calls.length = 0
  paper = { mode: 'perp', equity: 100_000, positions: [{ symbol: 'NVDA', marketValue: 300_000 }, { symbol: 'AMD', marketValue: 200_000 }, { symbol: 'CRWV', marketValue: 50_000 }] as Portfolio['positions'] }
  real = []
  const routes = new Map<string, (c: { s: object; q: URLSearchParams }) => unknown>()
  registerRisk((_, path, handler) => routes.set(path, handler), {
    paper: () => paper as Portfolio, real: () => real as LiveAccount[],
    tradable: [{ symbol: 'NVDA', name: 'NVIDIA', price: 180 }, { symbol: 'MU', name: 'Micron', price: 100 }], refuse: (_, __, message) => new Error(message),
  })
  vi.stubGlobal('fetch', async (input: string) => {
    const url = new URL(input)
    calls.push(url.pathname + url.search)
    try {
      return Response.json(routes.get(url.pathname)!({ s: {}, q: url.searchParams }))
    } catch (e) {
      return Response.json({ error: { code: 'bad_request', message: (e as Error).message } }, { status: 400 })
    }
  })
  stubSession()
})

describe('the link', () => {
  it('holds what was asked and leaves the defaults out', () => {
    const q = { ...RISK_BLANK, chips: -10, symbol: 'MU', side: 'short' as const, size: 500, leverage: 5 }
    expect(writeRisk(q)).toBe('?chips=-10&symbol=MU&side=short&size=500&lev=5')
    expect(readRisk(new URLSearchParams(writeRisk(q)))).toEqual(q)
    expect(writeRisk({ ...RISK_BLANK, size: 9 })).toBe('') // a size without a market asks nothing
    expect(riskPath({ book: 'paper', symbol: 'NVDA' })).toBe('/risk?book=paper&symbol=NVDA')
    expect(asked(RISK_BLANK)).toBe(false)
    expect(readRisk(new URLSearchParams('chips=-99&size=x&lev=900&side=up'))).toEqual(RISK_BLANK)
  })
})

describe('the words', () => {
  const s = { past: { days: 2513, liquidated: 0, maybe: 0, need: 0 }, roomPct: null, roomKnown: false } as unknown as RiskSummary
  it('never calls an unknown fine', () => {
    expect([liquidated(s), room(s), collateral(s)]).toEqual(['Unknown', 'Unknown', 'Unknown'])
    const some = { ...s, past: { ...s.past, liquidated: 2, need: 10.2 } }
    expect([liquidated(some), collateral(some)]).toEqual(['At least 2', 'At least $11'])
    const known = { ...s, roomKnown: true }
    expect([liquidated(known), room(known), collateral(known)]).toEqual(['None', 'No move does', 'None needed'])
    expect(room({ ...known, roomPct: 0 })).toBe('None left')
    expect(liquidated({ ...known, past: { ...s.past, maybe: 3 } })).toBe('None for certain, 3 possible')
  })
  it('names the day and the end of it', () => {
    const p = { kind: 'gap', from: '2024-08-03', to: '2024-08-04', weekend: true, fate: 'liquidated', on: '2024-08-04', lost: ['SMSN'], need: 272.88 } as RiskPast
    expect(when(p)).toBe('Weekend of Aug 3, 2024')
    expect(when({ ...p, weekend: false, to: '2024-08-02' })).toBe('Night before Aug 2, 2024')
    expect(ending(p)).toBe('SMSN liquidated. $273 more collateral would have kept it.')
    expect(ending({ ...p, fate: 'unknown' })).toMatch(/unknown/)
    expect(ending({ ...p, fate: 'none' })).toBe('')
  })
})

describe('RiskPage', () => {
  it('sends a slider’s resting place only and compares a trade with now', async () => {
    const { user } = renderPage(<RiskPage />, { route: '/risk' })
    await screen.findByText(/^2 positions, about 1\.0 separate bets/)
    expect(calls).toEqual(['/api/risk'])
    expect(screen.getByText(/^9\.1% of your exposure could not be played/)).toBeVisible()
    expect(screen.getByText('$50,000, 66 days of history, too few')).toBeVisible()

    const slider = screen.getByRole('slider', { name: 'Chip stocks' })
    for (const v of [-5, -8, -12]) fireEvent.change(slider, { target: { value: v } })
    await screen.findByText(/^This move comes to/)
    expect(calls.slice(1)).toEqual(['/api/risk/what-if?book=paper&chips=-12'])
    await waitFor(() => expect(currentPath()).toBe('/risk?chips=-12'))

    await user.type(screen.getByLabelText('Market of the trade'), 'mu{Enter}')
    const after = await screen.findByRole('row', { name: /^Worst past day/ })
    expect(within(after).getAllByRole('cell')).toHaveLength(2)
    expect(calls.at(-1)).toBe('/api/risk/what-if?book=paper&chips=-12&symbol=MU&side=long&size=1000&leverage=20')
    expect(screen.getByRole('link', { name: 'Go to MU on paper' })).toHaveAttribute('href', '/trade/MU')
  })

  it('shows one account at a time, and a real one without its money as unknown', async () => {
    real = [{ id: 'r1', label: 'By hand', estimated: true, equity: null, syncedAt: null, positions: [{ symbol: 'NVDA', known: true, side: 'long', qty: 100, mark: 180, marginMode: 'cross' }] as LiveAccount['positions'] }]
    const { user } = renderPage(<RiskPage />, { route: '/risk' })
    await user.click(await screen.findByRole('button', { name: /By hand/ }))
    expect(screen.getByText(/read-only, equity and margin estimated/)).toBeVisible()
    expect(screen.getAllByText('Unknown')).toHaveLength(3)
    expect(screen.getAllByText(/^Whether it lasts is unknown/).length).toBeGreaterThan(0)
    expect(screen.queryByText(/AMD/)).toBeNull()
    await waitFor(() => expect(currentPath()).toBe('/risk?book=r1'))
  })

  it('says what is missing without paper prices, and still answers for the real account', async () => {
    paper = { ...paper, positions: paper.positions!.map((p) => ({ ...p, marketValue: null as never })) }
    real = [{ id: 'r1', label: 'Main', estimated: false, equity: 5_000, syncedAt: null, positions: [{ symbol: 'NVDA', known: true, side: 'long', qty: 100, mark: 180, marginMode: 'cross' }] as LiveAccount['positions'] }]
    const { user } = renderPage(<RiskPage />, { route: '/risk' })
    expect(await screen.findByText(/^Live prices can't be read right now\./)).toBeVisible()
    expect(screen.getByText('There is no live price for what is open here, so no past day can be played on it.')).toBeVisible()
    expect(screen.getAllByText('Unknown')).toHaveLength(6) // every figure, the net size too
    expect(screen.getAllByText('no price just now')).toHaveLength(3)
    expect(screen.queryByText(/None|\$0|a year of daily prices/)).toBeNull()
    await user.click(screen.getByRole('button', { name: /Main/ }))
    expect(screen.getByText(/^The worst day since/)).toBeVisible()
    expect(screen.queryByText(/can't be read/)).toBeNull()
  })

  it('has no liquidation to tell of on standard rules, and tries a trade on an empty account', async () => {
    paper = { ...paper, mode: 'standard' as Portfolio['mode'] }
    const first = renderPage(<RiskPage />, { route: '/risk' })
    await screen.findByText(/^2 positions/)
    expect(screen.queryByText('Past days liquidated')).toBeNull()
    expect(screen.queryByText(/It would have lasted/)).toBeNull()
    first.unmount()
    paper = { ...paper, positions: [] }
    renderPage(<RiskPage />, { route: '/risk?symbol=NOPE' })
    expect(await screen.findByRole('heading', { name: 'Nothing is open' })).toBeVisible()
    expect(await screen.findByRole('alert')).toHaveTextContent('Unknown symbol.')
    expect(screen.queryByRole('slider', { name: 'Coins' })).toBeNull()
    await act(async () => {})
  })
})
