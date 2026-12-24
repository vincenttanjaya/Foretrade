import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../lib/api'
import type { Portfolio } from '../../lib/types'
import * as fx from '../../test/fixtures'
import { renderPage, stubSession } from '../../test/utils'
import { TradePage } from './TradePage'

beforeEach(() => {
  vi.spyOn(api, 'candles').mockResolvedValue({ candles: [{ t: 1_759_363_200, o: 84_000, h: 84_300, l: 83_900, c: 84_213.2, v: 10 }] })
  vi.spyOn(api, 'trades').mockResolvedValue({ trades: [] })
  vi.spyOn(api, 'perpRules').mockResolvedValue(fx.perpRules)
  vi.spyOn(api, 'derivatives').mockResolvedValue({ derivatives: fx.derivatives({ fundingRatePct: 0.001 }) })
})

async function manual(portfolio: Portfolio = fx.flatPerpPortfolio, symbol = 'BTC') {
  stubSession({ portfolio })
  const r = renderPage(<TradePage />, { route: `/trade/${symbol}`, path: '/trade/:symbol' })
  await r.user.click(within(screen.getByRole('group', { name: 'Order panel' })).getByRole('button', { name: 'Manual' }))
  await screen.findByText(/· live$/)
  return r
}
const row = (label: string | RegExp) => screen.getByText(label, { selector: 'dt' }).nextSibling as HTMLElement
const confirm = (side = 'buy') => screen.getByRole('button', { name: `Confirm ${side} (paper)` })

describe('the ticket on perp exchange rules', () => {
  it('shows the margin, fee, funding and liquidation price of the order as it is typed, then sends its leverage', async () => {
    const order = vi.spyOn(api, 'placeOrder').mockResolvedValue({ trade: fx.trade({ symbol: 'BTC' }), portfolio: { ...fx.perpPortfolio, revision: 2 } })
    const { user } = await manual()
    const slider = await screen.findByRole('slider', { name: 'Leverage' })
    expect(slider).toHaveValue('5') // a new position starts at the lowest cap, not the highest
    expect(slider).toHaveAttribute('max', '100')
    fireEvent.change(slider, { target: { value: '20' } })
    expect(slider).toHaveAttribute('aria-valuetext', '20×')
    expect(screen.queryByText('Est. liquidation')).toBeNull() // the standard ticket's isolated margin and its stop

    await user.type(screen.getByLabelText('Order size (USD)'), '400000')
    // By hand: 399,920.016 at the mark. Margin / 20. Maintenance 100,000 × 0.432% + 299,920.016 × 0.732% = 2,627.41 of 99,792.02.
    expect(row('Margin needed')).toHaveTextContent('$19,996.00')
    expect(row('Est. fee (0.032%)')).toHaveTextContent('$128.00')
    expect(row('Est. funding per day')).toHaveTextContent('You pay $95.98') // 399,920.016 × 0.00001 × 24
    expect(row('Margin ratio after')).toHaveTextContent('2.6%')
    expect(row('Account liquidated at')).toHaveTextContent('BTC $63,601.88 (-24.5%)')
    expect(screen.getByText(/At 20×, a 5% move against you is the whole margin of a position up to \$5M/)).toBeInTheDocument()
    expect(screen.getByText(/100× on the first \$100K, 75× to \$500K, .* PopDEX’s terms for BTCUSDT\./)).toBeInTheDocument()

    await user.type(screen.getByLabelText('Stop loss'), '63000')
    expect(screen.getByText(/This stop is past \$63,601\.88, where the account is liquidated/)).toBeInTheDocument()
    await user.clear(screen.getByLabelText('Stop loss'))

    await user.click(confirm())
    expect(order).toHaveBeenCalledWith({
      proposalId: expect.any(String),
      symbol: 'BTC', side: 'buy', notional: 400_000, leverage: 20, stopLoss: undefined, takeProfit: undefined, source: 'manual', note: undefined,
    })
  })

  it('says how much fits when the margin runs out, and the Max chip stays inside it', async () => {
    const { user } = await manual()
    await screen.findByRole('slider', { name: 'Leverage' })
    await user.type(screen.getByLabelText('Order size (USD)'), '600000') // 5×: 119,976 of margin on 100,000
    expect(screen.getByText(/^Not enough margin\. The most you can buy at 5× is about \$49[6-8],\d{3}\.\d\d\.$/)).toBeInTheDocument()
    expect(confirm()).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Max' }))
    expect(screen.queryByText(/Not enough margin/)).toBeNull()
    expect(confirm()).toBeEnabled()
  })

  it('a limit order carries its leverage, and an open position sets the starting one', async () => {
    const alert = vi.spyOn(api, 'createAlert').mockResolvedValue({ alert: fx.alert() })
    const btc = { ...fx.perpPosition, symbol: 'BTC', qty: 1, avgPrice: 84_000, markPrice: 84_213.2, perp: { ...fx.perpPosition.perp!, leverage: 12 } }
    const { user } = await manual({ ...fx.perpPortfolio, positions: [btc] })
    await waitFor(() => expect(screen.getByRole('slider', { name: 'Leverage' })).toHaveValue('12'))
    await user.click(screen.getByRole('button', { name: 'Limit' }))
    await user.type(screen.getByLabelText('Order size (USD)'), '2000')
    await user.click(screen.getByRole('button', { name: /^Place limit buy/ }))
    expect(alert).toHaveBeenCalledWith(expect.objectContaining({ symbol: 'BTC', op: 'below', notional: 2000, leverage: 12 }))
  })

  it('marks a cap the venue does not publish as an estimate', async () => {
    vi.mocked(api.perpRules).mockResolvedValue({ ...fx.perpRules, symbols: { BTC: fx.perpRules.symbols.PLTR } })
    await manual()
    expect(await screen.findByText('up to 5× (our estimate, not on PopDEX)')).toBeInTheDocument()
    expect(screen.getByText(/PopDEX has no contract for this one, so its most cautious terms stand in/)).toBeInTheDocument()
  })

  it('refuses an instrument without a perpetual and points to the account', async () => {
    vi.mocked(api.perpRules).mockResolvedValue({ ...fx.perpRules, symbols: {} })
    const { user } = await manual()
    expect(await screen.findByText(/BTC has no perpetual here/)).toBeInTheDocument()
    await user.type(screen.getByLabelText('Order size (USD)'), '1000')
    expect(confirm()).toBeDisabled()
    expect(screen.queryByRole('slider')).toBeNull()
  })

  it('a standard account keeps the standard ticket and reads no perp rules', async () => {
    await manual(fx.portfolio)
    expect(screen.getByRole('group', { name: 'Leverage' })).toBeInTheDocument()
    expect(screen.getByLabelText('Amount (USD)')).toBeInTheDocument()
    expect(screen.getByText('Est. fee (0.1%)')).toBeInTheDocument()
    expect(api.perpRules).not.toHaveBeenCalled()
  })
})

it('the positions table shows leverage, liquidation price and funding', async () => {
  await manual(fx.perpPortfolio)
  const cells = within((await screen.findByRole('button', { name: 'Close NVDA position at market' })).closest('tr')!)
  expect(cells.getByText('Long · 20×')).toBeInTheDocument()
  expect(cells.getByText('$156.5356')).toBeInTheDocument()
  expect(cells.getByText('-$12.50')).toBeInTheDocument()
})
