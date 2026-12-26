import { screen, waitFor, within } from '@testing-library/react'
import { useState } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../lib/api'
import { carriedText, exitsApi } from '../../lib/exits'
import * as fx from '../../test/fixtures'
import { renderPage, stubSession } from '../../test/utils'
import { blankTicket, OrderTicket, type Ticket } from './OrderTicket'

function Harness({ symbol, price }: { symbol: string; price: number }) {
  const [ticket, setTicket] = useState<Ticket>(blankTicket())
  return <OrderTicket symbol={symbol} price={price} ticket={ticket} onChange={setTicket} onFilled={() => {}} />
}
const question = () => screen.getByRole('group', { name: 'How sure are you?' })
const chance = (p: number) => within(question()).getByRole('button', { name: `${p}%` })

async function open(portfolio = fx.emptyPortfolio, symbol = 'SOL', price = 150) {
  stubSession({ portfolio })
  const r = renderPage(<Harness symbol={symbol} price={price} />)
  await screen.findByText(portfolio === fx.emptyPortfolio ? '$200,000.00' : '$194,388.00')
  return r
}

beforeEach(() => {
  vi.spyOn(api, 'alerts').mockResolvedValue({ alerts: [] })
})

describe('the ticket’s question', () => {
  it('goes along with the order that opens a position, and only that one time', async () => {
    const order = vi.spyOn(api, 'placeOrder').mockResolvedValue({ trade: fx.trade({ symbol: 'SOL' }), portfolio: fx.emptyPortfolio })
    const { user } = await open()
    expect(question()).toHaveAccessibleDescription(/^The chance that it closes with a profit after fees and funding\./)
    await user.type(screen.getByLabelText('Amount (USD)'), '1000')
    await user.click(chance(70))
    expect(chance(70)).toHaveAttribute('aria-pressed', 'true')
    await user.click(screen.getByRole('button', { name: 'Confirm buy (paper)' }))
    expect(order).toHaveBeenLastCalledWith(expect.objectContaining({ sure: 70 }))
    await waitFor(() => expect(chance(70)).toHaveAttribute('aria-pressed', 'false')) // the next trade is another question
  })

  it('is optional: nothing waits for it, and a second tap takes it back', async () => {
    const order = vi.spyOn(api, 'placeOrder').mockResolvedValue({ trade: fx.trade({ symbol: 'SOL' }), portfolio: fx.emptyPortfolio })
    const { user } = await open()
    await user.type(screen.getByLabelText('Amount (USD)'), '1000')
    await user.click(chance(80))
    await user.click(chance(80))
    await user.click(screen.getByRole('button', { name: 'Confirm buy (paper)' }))
    expect(order).toHaveBeenLastCalledWith(expect.objectContaining({ sure: undefined }))
  })

  it('forgets an answer about the other side', async () => {
    const { user } = await open()
    await user.click(chance(60))
    await user.click(screen.getByRole('button', { name: /Sell$/ }))
    expect(chance(60)).toHaveAttribute('aria-pressed', 'false')
  })

  it('is not asked of an order that adds to a position or trims it, but of one that turns it round', async () => {
    const held = fx.portfolio.positions[0]
    const { user } = await open(fx.portfolio, held.symbol, held.avgPrice)
    expect(screen.queryByText('How sure are you?')).toBeNull()
    await user.type(screen.getByLabelText('Amount (USD)'), '10')
    expect(screen.queryByText('How sure are you?')).toBeNull()
    await user.click(screen.getByRole('button', { name: held.qty > 0 ? /Sell$/ : /Buy$/ }))
    expect(screen.queryByText('How sure are you?')).toBeNull()
    await user.clear(screen.getByLabelText('Amount (USD)'))
    await user.type(screen.getByLabelText('Amount (USD)'), String(Math.ceil(Math.abs(held.qty) * held.avgPrice * 1.5)))
    expect(question()).toBeVisible()
  })

  it('goes on both orders of a pair', async () => {
    const pair = vi.spyOn(exitsApi, 'pair').mockResolvedValue({ alerts: [] })
    const { user } = await open()
    await user.click(screen.getByRole('button', { name: 'Limit' }))
    await user.type(screen.getByLabelText('Amount (USD)'), '1000')
    await user.click(screen.getByRole('button', { name: /^Or at a second price/ }))
    await user.type(screen.getByLabelText('Trigger'), '160')
    await user.click(chance(60))
    await user.click(screen.getByRole('button', { name: /^Place both orders/ }))
    await waitFor(() => expect(pair).toHaveBeenCalledOnce())
    expect(pair.mock.calls[0][0].map((o) => o.sure)).toEqual([60, 60])
  })

  it('shows on an order that waits', () => {
    expect(carriedText({ sure: 70 })).toBe('you said 70%')
  })
})
