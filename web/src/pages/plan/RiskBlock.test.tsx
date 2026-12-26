import { screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi, type MockInstance } from 'vitest'
import { api, ApiError } from '../../lib/api'
import { plan, type CheckLine, type OrderCheck, type PlanToday, type SizeAnswer, type SizedPosition } from '../../lib/plan'
import * as fx from '../../test/fixtures'
import { renderPage, stubSession } from '../../test/utils'
import { TradePage } from '../trade/TradePage'

const verdict = (...lines: CheckLine[]): OrderCheck => ({
  level: lines.some((l) => l.level === 'blocked') ? 'blocked' : lines.some((l) => l.level === 'careful') ? 'careful' : 'ok', lines, rules: lines.length, fits: true, price: 84_213.2,
})
const noStop: CheckLine = { key: 'stopRequired', level: 'careful', tick: true, text: 'No stop on BTC. Your rule is that every position has one.' }
const tooMuch: CheckLine = { key: 'riskPerTrade', level: 'careful', tick: true, text: 'With no stop this position can lose $5,000, 5% of your equity. Your limit is 1%.' }
const dayGone: CheckLine = { key: 'dayLoss', level: 'blocked', tick: false, text: 'You are down $3,100 today and your limit is 3% ($3,000), so nothing new until tomorrow. Closing or reducing still works.' }

const period = { endsAt: '2026-12-26T17:00:00Z', pnl: 0, pnlPct: 0, limitUsd: null, mode: '' as const, hit: false, reachedAt: null }
const today = (over: Partial<PlanToday> = {}): PlanToday => ({
  timeZone: 'Asia/Jakarta', rules: 0, equity: 100_000, day: period, week: period, openRiskUsd: 0, openRiskPct: 0, unstopped: [], leverage: 0, positions: 0, losingStreak: 0, coolDownUntil: null, ...over,
})
const sized: SizedPosition = { qty: 0.4, notional: 33_685.28, riskUsd: 1000, costs: 47.1, stopPct: 2.8, leverage: 5, margin: 6737.06, fits: true, liquidated: false, liquidation: 61_000, warning: '' }
const answer = (size: SizedPosition | null): SizeAnswer => ({
  equity: 100_000, entry: 84_213.2, size, range: { usd: 2526.4, pct: 3 }, stops: [{ ranges: 1, price: 81_687, pct: 3 }, { ranges: 1.5, price: 80_424, pct: 4.5 }, { ranges: 2, price: 79_160, pct: 6 }],
})

let check: MockInstance<typeof plan.check>
let size: MockInstance<typeof plan.size>
let order: MockInstance<typeof api.placeOrder>
beforeEach(() => {
  vi.spyOn(api, 'candles').mockResolvedValue({ candles: [{ t: 1_759_363_200, o: 84_000, h: 84_300, l: 83_900, c: 84_213.2, v: 10 }] })
  vi.spyOn(api, 'trades').mockResolvedValue({ trades: [] })
  vi.spyOn(api, 'perpRules').mockResolvedValue(fx.perpRules)
  vi.spyOn(api, 'derivatives').mockResolvedValue({ derivatives: null })
  vi.spyOn(plan, 'today').mockResolvedValue(today())
  check = vi.spyOn(plan, 'check').mockResolvedValue(verdict())
  size = vi.spyOn(plan, 'size').mockImplementation(async (r) => answer(r.stopLoss ? sized : null))
  order = vi.spyOn(api, 'placeOrder').mockResolvedValue({ trade: fx.trade({ symbol: 'BTC' }), portfolio: { ...fx.flatPerpPortfolio, revision: 2 } })
})

async function ticket() {
  stubSession({ portfolio: fx.flatPerpPortfolio })
  const r = renderPage(<TradePage />, { route: '/trade/BTC', path: '/trade/:symbol' })
  await r.user.click(within(screen.getByRole('group', { name: 'Order panel' })).getByRole('button', { name: 'Manual' }))
  await screen.findByText(/· live$/)
  await screen.findByRole('slider', { name: 'Leverage' })
  return r
}
const amount = () => screen.getByLabelText('Order size (USD)')
const risk = () => screen.getByLabelText('Lose at most, in percent of your equity')
const confirm = () => screen.getByRole('button', { name: 'Confirm buy (paper)' })

describe('the ticket sizes from what the user is willing to lose', () => {
  it('offers stops when there is none, then fills in the size and keeps it in step', async () => {
    const { user } = await ticket()
    await user.type(risk(), '1')
    await user.click(await screen.findByRole('button', { name: 'Stop at $80,424.00, 1.5 average days’ range away' }))
    expect(screen.getByLabelText('Stop loss')).toHaveValue(80_424)
    await waitFor(() => expect(amount()).toHaveValue(33_685.28))
    expect(size).toHaveBeenLastCalledWith({ symbol: 'BTC', side: 'buy', riskPct: 1, stopLoss: 80_424, leverage: 5 }, expect.any(AbortSignal))
    expect(screen.getByText(/\bloses/)).toHaveTextContent('$33,685 loses $1,000 at your stop, $47.10 of it fees and slippage. Margin $6,737 at 5×. Est. liquidation $61,000.00.')

    size.mockResolvedValue(answer({ ...sized, notional: 67_370.5, riskUsd: 2000 })) // still ours: a new risk refills it
    await user.clear(risk())
    await user.type(risk(), '2')
    await waitFor(() => expect(amount()).toHaveValue(67_370.5))
  })

  it('never overwrites an amount the user typed; it offers the worked-out one', async () => {
    const { user } = await ticket()
    await user.type(amount(), '5000')
    await user.type(screen.getByLabelText('Stop loss'), '80424')
    await user.type(risk(), '1')
    const use = await screen.findByRole('button', { name: 'Use $33,685 instead' })
    expect(amount()).toHaveValue(5000)
    await user.click(use)
    expect(amount()).toHaveValue(33_685.28)
  })

  it('warns when liquidation comes before the stop, and refuses a share that is not one', async () => {
    size.mockResolvedValue(answer({ ...sized, liquidated: true, liquidation: 80_508, warning: 'At 20× a 4.4% fall ends this position. Your stop is 6% away, so it would be liquidated first.' }))
    const { user } = await ticket()
    await user.type(risk(), '1')
    expect(await screen.findByText(/^At 20× a 4\.4% fall ends this position\./)).toBeInTheDocument()
    await user.clear(risk())
    await user.type(risk(), '150')
    expect(screen.getByText('Enter a share over 0% and up to 100%.')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByText(/^At 20×/)).toBeNull())
  })
})

describe('the ticket holds the order to the rules', () => {
  it('asks for each reminder, sends the ticks with the order, and asks again for another size', async () => {
    check.mockResolvedValue(verdict(noStop, tooMuch))
    const { user } = await ticket()
    await user.type(amount(), '5000')
    const first = await screen.findByRole('checkbox', { name: noStop.text })
    expect(check).toHaveBeenLastCalledWith({ symbol: 'BTC', side: 'buy', notional: 5000, leverage: 5 })
    await waitFor(() => expect(confirm()).toBeDisabled())
    await user.click(first)
    expect(confirm()).toBeDisabled()
    await user.click(screen.getByRole('checkbox', { name: tooMuch.text }))
    expect(confirm()).toBeEnabled()

    await user.type(amount(), '0') // $50,000 is another order than the one the ticks were for
    expect(confirm()).toBeDisabled()
    for (const box of screen.getAllByRole('checkbox')) await user.click(box)
    await user.click(confirm())
    await waitFor(() => expect(order).toHaveBeenCalledWith(expect.objectContaining({ notional: 50_000, accept: ['stopRequired', 'riskPerTrade'] })))
  })

  it('a stop-me rule leaves nothing to tick and nothing to press', async () => {
    check.mockResolvedValue(verdict(dayGone))
    const { user } = await ticket()
    await user.type(amount(), '5000')
    expect(await screen.findByText(dayGone.text)).toBeInTheDocument()
    expect(screen.getByText('Blocked')).toBeInTheDocument()
    expect(screen.queryByRole('checkbox', { name: /./ })).toBeNull()
    await waitFor(() => expect(confirm()).toBeDisabled())
    expect(order).not.toHaveBeenCalled()
  })

  it('a check that fails says so and leaves the order to the server', async () => {
    check.mockRejectedValueOnce(new ApiError(503, 'upstream', 'down'))
    const { user } = await ticket()
    await user.type(amount(), '5000')
    expect(await screen.findByText(/Your rules couldn’t be checked just now\. The server still holds the order to them\./)).toBeInTheDocument()
    expect(confirm()).toBeEnabled()
    check.mockResolvedValue(verdict(dayGone))
    await user.click(screen.getByRole('button', { name: 'Check again' }))
    expect(await screen.findByText(dayGone.text)).toBeInTheDocument()
    await waitFor(() => expect(confirm()).toBeDisabled())
  })
})

describe('the daily limit banner', () => {
  it('is absent without a limit', async () => {
    await ticket()
    expect(await screen.findByRole('link', { name: 'Set my rules' })).toHaveAttribute('href', '/account/rules')
    expect(screen.queryByText(/ limit$/)).toBeNull()
  })
  it('shows today against the limit and what is left', async () => {
    vi.mocked(plan.today).mockResolvedValue(today({ rules: 1, day: { ...period, pnl: -1200, pnlPct: -1.2, limitUsd: 3000, mode: 'stop' } }))
    await ticket()
    expect(await screen.findByText('$1,800 left')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'My rules' })).toBeInTheDocument()
  })
  it('says when the limit is reached, and when today is unknown', async () => {
    vi.mocked(plan.today).mockResolvedValue(today({ rules: 1, day: { ...period, pnl: -3100, pnlPct: -3.1, limitUsd: 3000, mode: 'stop', hit: true }, losingStreak: 4, coolDownUntil: '2026-12-25T12:00:00Z' }))
    await ticket()
    expect(await screen.findByText(/^Nothing new until /)).toBeInTheDocument()
    expect(screen.getByText(/^4 losing trades in a row\. Cool-down until /)).toBeInTheDocument()
  })
})
