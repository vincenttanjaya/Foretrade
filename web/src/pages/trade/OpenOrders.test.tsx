import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { useState } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../lib/api'
import { exitsApi } from '../../lib/exits'
import * as fx from '../../test/fixtures'
import { renderPage, stubSession } from '../../test/utils'
import { blankTicket, OrderTicket, type Ticket } from './OrderTicket'
import { TradesTable } from './tables'

/** The ticket as TradePage holds it; "Use plan" stands in for the Copilot's pre-fill. */
function Harness() {
  const [ticket, setTicket] = useState<Ticket>(blankTicket())
  return (
    <>
      <OrderTicket symbol="SOL" price={150} ticket={ticket} onChange={setTicket} onFilled={() => {}} />
      <button type="button" onClick={() => setTicket({ ...blankTicket(), amount: '500', source: 'copilot', note: 'Copilot swing plan' })}>
        Use plan
      </button>
    </>
  )
}

beforeEach(() => {
  stubSession()
})

describe('OrderTicket · Limit', () => {
  it('places a limit buy at the default trigger, 1% under the price, and lists it under the ticket', async () => {
    const list = vi.spyOn(api, 'alerts').mockResolvedValue({ alerts: [] })
    const create = vi.spyOn(api, 'createAlert').mockResolvedValue({ alert: fx.alert({ price: 148.5, stopLoss: 140 }) })
    const { user } = renderPage(<Harness />)
    await screen.findByText('$194,388.00') // buying power: the portfolio has loaded
    expect(screen.queryByRole('region', { name: 'Open orders' })).toBeNull() // none yet
    await user.click(screen.getByRole('button', { name: 'Limit' }))
    expect(screen.getByLabelText('Trigger price')).toHaveValue(148.5)
    expect(screen.getByText('-1.00% from the live $150.00')).toBeInTheDocument()
    await user.type(screen.getByLabelText('Amount (USD)'), '1000')
    await user.type(screen.getByLabelText('Stop loss'), '140')
    await user.type(screen.getByLabelText('Take profit'), '165')
    expect(
      screen.getByText('Fills at market (± 2 bps) once SOL trades at or below $148.50, checked every 15 s. Buying power is checked when it fills.'),
    ).toBeInTheDocument()

    list.mockResolvedValue({ alerts: [fx.alert({ price: 148.5, stopLoss: 140 })] })
    await user.click(screen.getByRole('button', { name: 'Place limit buy · $1,000 at $148.50' }))
    expect(create).toHaveBeenCalledWith({
      proposalId: expect.any(String),
      symbol: 'SOL',
      op: 'below',
      price: 148.5,
      action: 'buy',
      notional: 1000,
      stopLoss: 140,
      takeProfit: 165,
      note: undefined,
      source: 'ticket',
    })
    expect(await screen.findByText('Limit buy placed')).toBeInTheDocument()
    const orders = await screen.findByRole('region', { name: 'Open orders' })
    expect(within(orders).getByText('Open orders · 1')).toBeInTheDocument()
    expect(list).toHaveBeenLastCalledWith('active', expect.any(AbortSignal))
    expect(screen.getByLabelText('Amount (USD)')).toHaveValue(null) // ticket reset
  })

  it('derives the side of the trigger, refuses one at the price, and goes back to Market for a Copilot plan', async () => {
    vi.spyOn(api, 'alerts').mockResolvedValue({ alerts: [] })
    const { user } = renderPage(<Harness />)
    await screen.findByText('$194,388.00')
    await user.click(screen.getByRole('button', { name: 'Limit' }))
    await user.click(screen.getByRole('button', { name: /Sell/ }))
    expect(screen.getByLabelText('Trigger price')).toHaveValue(151.5) // 1% over for a sell: a breakout entry
    await user.type(screen.getByLabelText('Amount (USD)'), '200')
    expect(screen.getByText(/once SOL trades at or above \$151\.50/)).toBeInTheDocument()
    await user.clear(screen.getByLabelText('Trigger price'))
    await user.type(screen.getByLabelText('Trigger price'), '150')
    expect(screen.getByText('Set a trigger price above or below the live price.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Place limit sell/ })).toBeDisabled()

    await user.click(screen.getByRole('button', { name: 'Use plan' }))
    expect(screen.getByRole('button', { name: 'Market' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.queryByLabelText('Trigger price')).toBeNull()
  })
})

describe('a pair of limit orders', () => {
  it('sends both prices, each with its own stop and target, and holds back exits that fit only one', async () => {
    vi.spyOn(api, 'alerts').mockResolvedValue({ alerts: [] })
    const single = vi.spyOn(api, 'createAlert')
    const pair = vi.spyOn(exitsApi, 'pair').mockResolvedValue({ alerts: [] })
    const { user } = renderPage(<Harness />)
    await screen.findByText('$194,388.00')
    await user.click(screen.getByRole('button', { name: 'Limit' }))
    await user.type(screen.getByLabelText('Amount (USD)'), '1000')
    await user.type(screen.getByLabelText('Stop loss'), '140')
    await user.click(screen.getByRole('button', { name: /^Or at a second price/ }))
    const submit = () => screen.getByRole('button', { name: /^Place/ })
    expect(submit()).toBeDisabled()
    await user.type(screen.getByLabelText('Trigger'), '160')
    await user.type(screen.getByLabelText('Its stop'), '161')
    expect(screen.getByText('For a long, set this below the price.')).toBeInTheDocument()
    await user.clear(screen.getByLabelText('Its stop'))
    await user.type(screen.getByLabelText('Its stop'), '152')

    await user.click(screen.getByRole('button', { name: /^Exits/ }))
    await user.click(screen.getByRole('button', { name: 'Add a target' }))
    await user.type(screen.getByLabelText('Target 1 price'), '158') // past 148.50, not past 160
    expect(screen.getByRole('alert')).toHaveTextContent('At the second price: Set this above $160.00.')
    expect(submit()).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'R multiple' }))
    await user.type(screen.getByLabelText('Target 1 in R'), '2')

    await user.click(screen.getByRole('button', { name: 'Place both · $1,000 at $148.50 or $160.00' }))
    const shared = { symbol: 'SOL', action: 'buy', notional: 1000, source: 'ticket', exits: { targets: [{ r: 2, sharePct: 50 }] } }
    expect(pair).toHaveBeenCalledWith([
      expect.objectContaining({ ...shared, op: 'below', price: 148.5, stopLoss: 140, proposalId: expect.any(String) }),
      expect.objectContaining({ ...shared, op: 'above', price: 160, stopLoss: 152, proposalId: undefined }),
    ])
    expect(single).not.toHaveBeenCalled()
    expect(await screen.findByText('Both orders placed. The first to fill cancels the other.')).toBeInTheDocument()
    expect(screen.queryByLabelText('Its stop')).toBeNull() // the ticket starts clean
  })

  it('is cancelled in one go, and so are the steps of an entry', async () => {
    const group = (id: string, kind: 'oco' | 'staged', step: number, size: number) => ({ id, kind, step, size })
    vi.spyOn(api, 'alerts').mockResolvedValue({
      alerts: [
        fx.alert({ id: 'p1', group: group('pair', 'oco', 1, 2) }),
        fx.alert({ id: 'p2', op: 'above', price: 160, group: group('pair', 'oco', 2, 2) }),
        fx.alert({ id: 's3', price: 130, group: group('steps', 'staged', 3, 3) }),
        fx.alert({ id: 's2', price: 140, group: group('steps', 'staged', 2, 3) }),
        fx.alert({ id: 'last', price: 120, group: group('done', 'staged', 4, 4) }), // one left: its own Cancel is enough
      ],
    })
    const cancel = vi.spyOn(exitsApi, 'cancelGroup').mockResolvedValue(undefined)
    const { user } = renderPage(<Harness />)
    const orders = await screen.findByRole('region', { name: 'Open orders' })
    expect(within(orders).getAllByRole('button', { name: /^Cancel (all|the)/ }).map((b) => b.textContent)).toEqual(['Cancel the pair', 'Cancel all 2 steps from $140.00'])
    await user.click(within(orders).getByRole('button', { name: 'Cancel all 2 steps from $140.00' }))
    expect(cancel).toHaveBeenCalledExactlyOnceWith('steps')
    expect(await screen.findByText('2 steps cancelled.')).toBeInTheDocument()
  })
})

describe('OpenOrders', () => {
  it("lists this symbol's buy/sell price alerts (no schedules) and cancels one", async () => {
    vi.spyOn(api, 'alerts').mockResolvedValue({
      alerts: [
        fx.alert(),
        fx.alert({ id: 'al2', symbol: 'ETH' }),
        fx.alert({ id: 'al3', action: 'notify', notional: null, stopLoss: null, takeProfit: null }),
        fx.schedule({ id: 'sc2', symbol: 'SOL' }), // a weekly SOL buy: an automation, not an open order
      ],
    })
    const cancel = vi.spyOn(api, 'cancelAlert').mockResolvedValue(undefined)
    const { user } = renderPage(<Harness />)
    const orders = await screen.findByRole('region', { name: 'Open orders' })
    expect(within(orders).getByText('Open orders · 1')).toBeInTheDocument()
    expect(within(orders).getByRole('listitem')).toHaveTextContent('Buy $1,000 at ≤ $142.50 · SL $135.00 · TP $165.00')
    expect(within(orders).getByRole('link', { name: 'Automations' })).toHaveAttribute('href', '/automations?symbol=SOL')

    await user.click(within(orders).getByRole('button', { name: 'Cancel limit buy at $142.50' }))
    expect(cancel).toHaveBeenCalledWith('al1')
    expect(await screen.findByText('Limit buy cancelled.')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Open orders' })).toBeNull())
  })
})

describe('a limit order with exits and an expiry', () => {
  it('sends both, and the list says what waits with it', async () => {
    const list = vi.spyOn(api, 'alerts').mockResolvedValue({ alerts: [] })
    const exits = { targets: [{ price: 155, sharePct: 50 }], breakEven: true }
    const create = vi.spyOn(api, 'createAlert').mockResolvedValue({ alert: fx.alert({ price: 140 }) })
    const { user } = renderPage(<Harness />)
    await screen.findByText('$194,388.00')
    await user.click(screen.getByRole('button', { name: 'Limit' }))
    await user.type(screen.getByLabelText('Amount (USD)'), '1000')
    await user.clear(screen.getByLabelText('Trigger price'))
    await user.type(screen.getByLabelText('Trigger price'), '140')
    await user.selectOptions(screen.getByLabelText('Good for'), 'Until a time…')
    const submit = screen.getByRole('button', { name: 'Place limit buy · $1,000 at $140.00' })
    expect(submit).toBeDisabled()
    fireEvent.change(screen.getByLabelText('Expires at, your local time'), { target: { value: '2020-01-01T10:00' } })
    expect(screen.getByText('Pick a time from two minutes to a year ahead.')).toBeInTheDocument()
    await user.selectOptions(screen.getByLabelText('Good for'), '7 days')
    await user.click(screen.getByRole('button', { name: /^Exits/ }))
    await user.click(screen.getByRole('button', { name: 'Add a target' }))
    // The target is measured from the trigger, not from the price now: 145 is under the live 150 and still a profit.
    await user.type(screen.getByLabelText('Target 1 price'), '139')
    expect(screen.getByText('Set this above $140.00.')).toBeInTheDocument()
    await user.clear(screen.getByLabelText('Target 1 price'))
    await user.type(screen.getByLabelText('Target 1 price'), '145')

    list.mockResolvedValue({
      alerts: [fx.alert({ price: 140, stopLoss: null, takeProfit: null, exits, expiresAt: '2027-01-05T14:00:00Z', group: { id: 'g', kind: 'staged', step: 2, size: 4 } })],
    })
    const before = Date.now()
    await user.click(submit)
    const sent = create.mock.calls[0][0]
    expect(sent).toMatchObject({ price: 140, exits: { targets: [{ price: 145, sharePct: 50 }] } })
    expect(Date.parse(sent.expiresAt!) - before).toBeGreaterThanOrEqual(7 * 86_400_000)
    expect(Date.parse(sent.expiresAt!) - before).toBeLessThan(7 * 86_400_000 + 60_000)
    const orders = await screen.findByRole('region', { name: 'Open orders' })
    expect(within(orders).getByText(/^step 2 of 4 · 1 target · break-even after the first · until Jan 5, 2027, /)).toBeInTheDocument()
  })
})

describe('TradesTable · alert fills', () => {
  it('badges the Alert source and links its fill to Automations', () => {
    const ref = { kind: 'alert' as const, id: 'al1', label: 'Alert: SOL below $142.50' }
    renderPage(<TradesTable trades={[fx.trade({ symbol: 'SOL', source: 'alert', note: ref.label, ref })]} error="" onRetry={() => {}} empty={null} />)
    const link = screen.getAllByRole('link').find((a) => a.textContent?.includes('Alert'))!
    expect(link).toHaveAttribute('href', '/automations')
    expect(link).toHaveAttribute('title', 'Alert: SOL below $142.50')
  })
})
