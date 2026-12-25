import { screen, waitFor, within } from '@testing-library/react'
import { useState } from 'react'
import { describe, expect, it, vi } from 'vitest'
import { api, ApiError } from '../../lib/api'
import { exitsApi, type PositionExits } from '../../lib/exits'
import { usePortfolio } from '../../lib/portfolio'
import type { Portfolio, Position } from '../../lib/types'
import * as fx from '../../test/fixtures'
import { renderPage, stubSession } from '../../test/utils'
import { blankTicket, OrderTicket, type Ticket } from './OrderTicket'
import { PositionsTable } from './tables'

const sol = (over: Partial<Position> = {}): Position => ({
  symbol: 'SOL', qty: 20, avgPrice: 100, markPrice: 110, marketValue: 2200, unrealizedPnl: 200, unrealizedPnlPct: 10, stopLoss: 95, takeProfit: null, ...over,
})
const book = (p: Position): Portfolio => ({ ...fx.portfolio, positions: [p] })
const ladder: PositionExits = {
  targets: [
    { n: 1, price: 105, sharePct: 50, qty: 20, pnl: 96, filledAt: '2026-10-01T10:00:00Z', fillPrice: 105 },
    { n: 2, price: 120, sharePct: 25, qty: 10, pnl: 198.8, filledAt: null, fillPrice: null },
  ],
  breakEven: { price: 100.2, done: true },
  trail: null,
  stopKind: 'break_even',
}

function Table({ onChanged }: { onChanged?: () => void }) {
  const { portfolio } = usePortfolio()
  return <PositionsTable positions={portfolio?.positions ?? null} closing={null} onClose={() => {}} empty="none" onChanged={onChanged} />
}
async function manage(p: Position, onChanged?: () => void) {
  stubSession({ portfolio: book(p) })
  const r = renderPage(<Table onChanged={onChanged} />)
  await r.user.click(await screen.findByRole('button', { name: `Manage ${p.symbol} position` }))
  return r
}

describe('a position’s exits', () => {
  it('read as a ladder under the row', async () => {
    stubSession({ portfolio: book(sol({ exits: ladder, stopLoss: 100.2 })) })
    renderPage(<Table />)
    const list = await screen.findByRole('list', { name: 'SOL exits' })
    expect(within(list).getAllByRole('listitem').map((li) => li.textContent)).toEqual([
      expect.stringMatching(/^Break-even stopcloses what is left\$100\.20-8\.9%/),
      expect.stringMatching(/^Target 1filled · 20 SOL\$105\.00.*\+?\$96\.00/),
      expect.stringMatching(/^Target 2closes 50% · 10 SOL\$120\.00\+9\.1%/),
    ])
  })

  it('says plainly when nothing guards the position', async () => {
    stubSession({ portfolio: book(sol({ stopLoss: null })) })
    renderPage(<Table />)
    expect(await screen.findByText('No stop set. Nothing closes this but you.')).toBeInTheDocument()
  })

  it('saves the whole plan against the size it was made for, and leaves an untouched stop out', async () => {
    const set = vi.spyOn(exitsApi, 'set').mockResolvedValue({ portfolio: book(sol()) })
    const { user } = await manage(sol({ qty: -20, avgPrice: 100, markPrice: 90, stopLoss: 104 }))
    await user.click(screen.getByRole('button', { name: 'Three equal steps' }))
    expect(screen.getByLabelText('Target 1 in R')).toHaveValue(1)
    expect(screen.getAllByText(/Set this below \$90\.00\./)).toHaveLength(2) // 1R and 2R of $4 are behind the price
    expect(screen.getByRole('button', { name: 'Save exits' })).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Remove target 1' }))
    await user.click(screen.getByRole('button', { name: 'Remove target 1' }))
    await user.click(within(screen.getByRole('group', { name: 'Trail kind' })).getByRole('button', { name: 'ATR' }))
    await user.selectOptions(screen.getByLabelText('Bars'), '4h')
    await user.type(screen.getByLabelText('Start at profit'), '12')
    await user.click(screen.getByRole('button', { name: 'Save exits' }))
    expect(set).toHaveBeenCalledWith('SOL', { targets: [{ r: 3, sharePct: 33.4 }], breakEven: true, trail: { atr: 2, interval: '4h', armPct: 12 }, expectQty: -20 })
  })

  it('sends a changed stop, null for a cleared one, and keeps the form when the API refuses', async () => {
    const set = vi.spyOn(exitsApi, 'set').mockRejectedValueOnce(new ApiError(400, 'bad_request', 'The trailing stop is at $99.00; the stop can only be tighter.')).mockResolvedValue({ portfolio: book(sol()) })
    const { user } = await manage(sol())
    const stop = screen.getByLabelText('Stop loss')
    await user.clear(stop)
    await user.type(stop, '111')
    expect(screen.getByText('Set this below $110.00.')).toBeInTheDocument()
    await user.clear(stop)
    await user.type(stop, '98')
    await user.click(screen.getByRole('button', { name: 'Save exits' }))
    expect(await screen.findByText('The trailing stop is at $99.00; the stop can only be tighter.')).toBeInTheDocument()
    expect(stop).toHaveValue(98)
    await user.clear(stop)
    await user.click(screen.getByRole('button', { name: 'Save exits' }))
    await waitFor(() => expect(set).toHaveBeenCalledTimes(2))
    expect(set.mock.calls.map((c) => c[1])).toEqual([{ stopLoss: 98, expectQty: 20 }, { stopLoss: null, expectQty: 20 }])
  })
})

describe('closing part of a position', () => {
  it('sends nothing until the button under the shares, then the share once with an id', async () => {
    const close = vi.spyOn(exitsApi, 'closePart').mockResolvedValue({ trade: fx.trade({ symbol: 'SOL', side: 'sell', qty: 5, price: 109.98, realizedPnl: 49.35 }), portfolio: { ...book(sol({ qty: 15 })), revision: 2 } })
    const changed = vi.fn()
    const { user } = await manage(sol(), changed)
    const section = screen.getByRole('region', { name: 'Close part of SOL' })
    await user.click(within(section).getByRole('button', { name: '25%' }))
    expect(close).not.toHaveBeenCalled()
    expect(within(section).getByText('5 SOL, about $550.00. Realizes est. +$49.34 after the fee.')).toBeInTheDocument()
    await user.click(within(section).getByRole('button', { name: 'Close 25% at market (paper)' }))
    expect(close).toHaveBeenCalledExactlyOnceWith({ symbol: 'SOL', pct: 25, proposalId: expect.any(String) })
    expect(await screen.findByText('Closed 5 SOL at $109.98, realized +$49.35 (paper).')).toBeInTheDocument()
    expect(changed).toHaveBeenCalledOnce()
  })

  it('takes an exact size, refuses more than is held, and sends a lost answer again under the same id', async () => {
    const close = vi.spyOn(exitsApi, 'closePart').mockRejectedValueOnce(new ApiError(0, 'network', 'offline')).mockRejectedValue(new ApiError(409, 'conflict', 'This proposal was already filled.'))
    const { user } = await manage(sol())
    const size = screen.getByLabelText('Or an exact size')
    await user.type(size, '21')
    expect(screen.getByText('You hold 20 SOL. This only closes, it never flips.')).toBeInTheDocument()
    await user.clear(size)
    await user.type(size, '3')
    const send = () => user.click(screen.getByRole('button', { name: 'Close 3 SOL at market (paper)' }))
    await send()
    await waitFor(() => expect(close).toHaveBeenCalledTimes(1))
    await send()
    expect(await screen.findByText('Your first try did go through, so it was not closed twice.')).toBeInTheDocument()
    expect(close.mock.calls[0]).toEqual(close.mock.calls[1])
  })
})

describe('the ticket’s exits', () => {
  function Harness() {
    const [ticket, setTicket] = useState<Ticket>(blankTicket())
    return <OrderTicket symbol="SOL" price={100} ticket={ticket} onChange={setTicket} onFilled={() => {}} />
  }

  it('wait behind one line, hold a wrong plan back, and go with the order', async () => {
    stubSession({ portfolio: fx.emptyPortfolio })
    vi.spyOn(api, 'alerts').mockResolvedValue({ alerts: [] })
    const order = vi.spyOn(api, 'placeOrder').mockResolvedValue({ trade: fx.trade({ symbol: 'SOL' }), portfolio: fx.portfolio })
    const { user } = renderPage(<Harness />)
    await screen.findByText('$200,000.00')
    await user.type(screen.getByLabelText('Amount (USD)'), '1000')
    const line = screen.getByRole('button', { name: /^Exits/ })
    expect(line).toHaveTextContent('Targets, break-even, trailing stop')
    expect(screen.queryByRole('button', { name: 'Add a target' })).toBeNull()
    await user.click(line)
    await user.click(screen.getByRole('button', { name: 'Add a target' }))
    expect(screen.getByRole('button', { name: 'Confirm buy (paper)' })).toBeDisabled() // no price yet
    await user.type(screen.getByLabelText('Target 1 price'), '110')
    expect(screen.getByText('sells 5 SOL, est. +$49.34')).toBeInTheDocument()
    await user.click(screen.getByRole('checkbox', { name: /Move the stop to break-even/ }))
    expect(line).toHaveTextContent('1 target · break-even after the first')
    await user.click(screen.getByRole('button', { name: 'Confirm buy (paper)' }))
    expect(order).toHaveBeenCalledWith(expect.objectContaining({ exits: { targets: [{ price: 110, sharePct: 50 }], breakEven: true } }))
    await waitFor(() => expect(line).toHaveTextContent('Targets, break-even, trailing stop')) // a new ticket starts clean
  })
})
