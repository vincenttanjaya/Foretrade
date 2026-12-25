import { screen, waitFor, within } from '@testing-library/react'
import { useState } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError } from '../../lib/api'
import { exitsApi, type StagedPlan, type StagedPreview } from '../../lib/exits'
import { plan as rules } from '../../lib/plan'
import type { Portfolio } from '../../lib/types'
import * as fx from '../../test/fixtures'
import { renderPage, stubSession } from '../../test/utils'
import { blankTicket, OrderTicket, type Ticket } from './OrderTicket'

function Harness({ onFilled = () => {} }: { onFilled?: () => void }) {
  const [ticket, setTicket] = useState<Ticket>(blankTicket())
  return <OrderTicket symbol="NVDA" price={200} ticket={ticket} onChange={setTicket} onFilled={onFilled} />
}
/** What the API would answer: the steps at even prices, one status for each. */
const answer = (p: StagedPlan, over: Partial<StagedPreview> = {}, statuses: StagedPreview['steps'][number]['status'][] = []): StagedPreview => ({
  symbol: p.symbol, side: p.side, mark: 200, stopPnl: null, stopPnlPct: null, warnings: [], exits: null,
  steps: Array.from({ length: p.steps }, (_, i) => ({
    n: i + 1, price: 200 + ((p.to - 200) * i) / (p.steps - 1), notional: p.notional / p.steps, now: i === 0, status: statuses[i] ?? 'ok',
    qty: (i + 1) * 10, avgPrice: 200 - i * 5, value: (i + 1) * 2000, margin: p.leverage ? (i + 1) * 100 : null, marginRatioPct: null, liquidationPrice: p.leverage ? 150 + i : null,
  })),
  ...over,
})
const placed = { trade: fx.trade({ symbol: 'NVDA', price: 200.04 }), alerts: [fx.alert(), fx.alert({ id: 'b' }), fx.alert({ id: 'c' })] }

async function steps(portfolio: Portfolio = fx.emptyPortfolio, onFilled?: () => void) {
  stubSession({ portfolio })
  const r = renderPage(<Harness onFilled={onFilled} />)
  await screen.findByText(portfolio.perp ? '$69,800.01' : '$200,000.00')
  await r.user.click(screen.getByRole('button', { name: 'Steps' }))
  return r
}
const place = () => screen.getByRole('button', { name: /^Place/ })

beforeEach(() => {
  vi.spyOn(api, 'alerts').mockResolvedValue({ alerts: [] })
  vi.spyOn(api, 'perpRules').mockResolvedValue(fx.perpRules)
  vi.spyOn(rules, 'check').mockResolvedValue({ level: 'ok', rules: 0, fits: true, price: 200, lines: [] })
})

describe('a staged entry', () => {
  it('shows every step before it can be placed, then places exactly what was shown, once', async () => {
    const preview = vi.spyOn(exitsApi, 'previewSteps').mockImplementation(async (p) => ({ preview: answer(p, { stopPnl: -1520, stopPnlPct: -1.52 }) }))
    const send = vi.spyOn(exitsApi, 'placeSteps').mockResolvedValue({ ...placed, preview: answer({ symbol: 'NVDA', side: 'buy', to: 160, steps: 4, notional: 8000 }) })
    const filled = vi.fn()
    const { user } = await steps(undefined, filled)
    expect(place()).toBeDisabled()
    await user.click(screen.getByRole('button', { name: '−20%' }))
    expect(screen.getByLabelText('Last price')).toHaveValue(160)
    await user.type(screen.getByLabelText('Total size (USD)'), '8000')
    await user.type(screen.getByLabelText('Stop loss'), '150')
    const table = await screen.findByRole('region', { name: 'What each step does' })
    expect(within(table).getAllByRole('row')).toHaveLength(5)
    expect(within(table).getByText('At the stop with every step filled: est. -$1,520.00 (-1.5% of the account).')).toBeInTheDocument()
    const plan = { symbol: 'NVDA', side: 'buy', to: 160, steps: 4, notional: 8000, now: true, stopLoss: 150 }
    expect(preview).toHaveBeenLastCalledWith(plan, expect.any(AbortSignal))

    await waitFor(() => expect(place()).toBeEnabled())
    await user.selectOptions(screen.getByLabelText('Each step'), 'Larger each time')
    expect(place()).toBeDisabled() // what is on screen is no longer what would be placed
    await waitFor(() => expect(place()).toBeEnabled())
    await user.click(place())
    expect(send).toHaveBeenCalledExactlyOnceWith({ ...plan, weighting: 'rising', expiresAt: undefined, source: 'ticket', proposalId: expect.any(String) })
    expect(await screen.findByText('Step 1 filled at $200.04, 3 steps wait (paper).')).toBeInTheDocument()
    expect(filled).toHaveBeenCalledOnce()
  })

  it('warns when a step comes after liquidation, with leverage and margin on each step', async () => {
    const warning = 'Your account would be liquidated at about $151.00, before step 3 at $133.33. Use less leverage, a smaller size or a stop.'
    const preview = vi.spyOn(exitsApi, 'previewSteps').mockImplementation(async (p) => ({ preview: answer(p, { warnings: [warning] }, ['ok', 'no_margin', 'liquidated', 'liquidated']) }))
    const { user } = await steps({ ...fx.perpPortfolio, positions: [] })
    await user.click(screen.getByRole('button', { name: '−30%' }))
    await user.type(screen.getByLabelText('Total size (USD)'), '900000')
    const table = await screen.findByRole('region', { name: 'What each step does' })
    expect(preview.mock.lastCall![0]).toMatchObject({ leverage: 5 })
    expect(within(table).getByText('$100')).toBeInTheDocument()
    expect(within(table).getByText('step refused')).toBeInTheDocument()
    expect(within(table).getAllByText('after liquidation')).toHaveLength(2)
    expect(within(table).getByText(warning)).toBeInTheDocument()
  })

  it('holds the whole position to the user’s own rules, at its average price, without holding up the button', async () => {
    vi.spyOn(exitsApi, 'previewSteps').mockImplementation(async (p) => ({ preview: answer(p, {}, ['ok', 'ok', 'ok', 'no_margin']) }))
    const check = vi.mocked(rules.check).mockResolvedValue({ level: 'blocked', rules: 1, fits: true, price: 186, lines: [{ key: 'riskPerTrade', level: 'blocked', tick: false, text: 'This risks 4% of the account. Your limit is 2%.' }] })
    const { user } = await steps()
    await user.click(screen.getByRole('button', { name: '−20%' }))
    await user.type(screen.getByLabelText('Total size (USD)'), '8000')
    await user.type(screen.getByLabelText('Stop loss'), '150')
    const own = await screen.findByRole('region', { name: 'Your rules, for the whole position' })
    expect(await within(own).findByText('This risks 4% of the account. Your limit is 2%.')).toBeInTheDocument()
    expect(within(own).getByText('Would be blocked')).toBeInTheDocument()
    // The three steps that would fill: $2,000 each at $200, $186.67 and $173.33.
    expect(check).toHaveBeenLastCalledWith({ symbol: 'NVDA', side: 'buy', notional: 6000, price: 186.03, stopLoss: 150 })
    await waitFor(() => expect(place()).toBeEnabled())
  })

  it('refuses prices in the wrong order before asking, for a long and a short', async () => {
    const preview = vi.spyOn(exitsApi, 'previewSteps')
    const { user } = await steps()
    await user.type(screen.getByLabelText('Total size (USD)'), '30')
    expect(screen.getByText('At least $40 for 4 steps.')).toBeInTheDocument()
    await user.type(screen.getByLabelText('Last price'), '210')
    expect(screen.getByText('Set this below the first step.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Short on the way up' }))
    expect(screen.queryByText('Set this above the first step.')).toBeNull()
    await user.click(screen.getByRole('button', { name: 'At a price' }))
    expect(screen.getByLabelText('First price')).toHaveValue(204)
    await user.clear(screen.getByLabelText('First price'))
    await user.type(screen.getByLabelText('First price'), '190')
    expect(screen.getByText('Set this above $200.00, or start now.')).toBeInTheDocument()
    expect(preview).not.toHaveBeenCalled()
  })

  it('shows what the API refuses, and sends a lost answer again under the same id', async () => {
    const preview = vi.spyOn(exitsApi, 'previewSteps').mockRejectedValueOnce(new ApiError(400, 'bad_request', 'You hold NVDA the other way.')).mockImplementation(async (p) => ({ preview: answer(p) }))
    const send = vi.spyOn(exitsApi, 'placeSteps').mockRejectedValueOnce(new ApiError(0, 'network', 'offline')).mockRejectedValue(new ApiError(409, 'conflict', 'This entry was already placed.'))
    const { user } = await steps()
    await user.click(screen.getByRole('button', { name: '−10%' }))
    await user.type(screen.getByLabelText('Total size (USD)'), '8000')
    expect(await screen.findByText('You hold NVDA the other way.')).toBeInTheDocument()
    expect(place()).toBeDisabled()
    await user.type(screen.getByLabelText('Total size (USD)'), '0')
    await waitFor(() => expect(place()).toBeEnabled())
    expect(preview).toHaveBeenCalled()
    await user.click(place())
    await waitFor(() => expect(send).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(place()).toBeEnabled())
    await user.click(place())
    expect(await screen.findByText('Your first try did go through, so the steps were not placed twice.')).toBeInTheDocument()
    expect(send.mock.calls[0][0].proposalId).toBe(send.mock.calls[1][0].proposalId)
  })
})
