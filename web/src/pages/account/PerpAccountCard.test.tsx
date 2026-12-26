import { screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../lib/api'
import type { Portfolio } from '../../lib/types'
import * as fx from '../../test/fixtures'
import { renderPage, stubSession } from '../../test/utils'
import { AccountPage } from './AccountPage'

beforeEach(() => {
  vi.spyOn(api, 'copyPlans').mockResolvedValue({ plans: [] })
  vi.spyOn(api, 'trades').mockResolvedValue({ trades: [fx.trade({ symbol: 'NVDA', source: 'liquidation' })] })
  vi.spyOn(api, 'portfolioEquity').mockResolvedValue(fx.equityCurve())
  vi.spyOn(api, 'portfolioAttribution').mockResolvedValue({ sources: [{ source: 'funding', trades: 0, realizedPnl: -12.5, unrealizedPnl: 0, fees: 0, totalPnl: -12.5 }], totalPnl: -12.5 })
  vi.spyOn(api, 'portfolioReview').mockResolvedValue(fx.review())
  vi.spyOn(api, 'perpRules').mockResolvedValue(fx.perpRules)
})

const open = async (portfolio: Portfolio) => {
  stubSession({ portfolio })
  const r = renderPage(<AccountPage />, { route: '/account', path: '/account' })
  await screen.findByText(portfolio.mode === 'perp' ? 'Margin used' : 'Cash')
  return r
}
const perpWith = (over: Partial<NonNullable<Portfolio['perp']>>): Portfolio => ({ ...fx.perpPortfolio, perp: { ...fx.perpPortfolio.perp!, ...over } })

describe('an account on perp exchange rules', () => {
  it('shows its margin ratio, funding and which figures are estimates', async () => {
    const payments = vi.spyOn(api, 'perpFunding').mockResolvedValue({
      entries: [{ kind: 'funding', symbol: 'NVDA', at: '2026-12-24T15:00:00Z', qty: 2000, price: 200, rate: 0.0000125, amount: -12.5 }],
    })
    const { user } = await open(fx.perpPortfolio)
    const hero = screen.getByRole('region', { name: 'Account summary' })
    expect(within(hero).getByText('Margin used').nextSibling).toHaveTextContent('$29,992.00')
    expect(within(hero).getByText('Free margin').nextSibling).toHaveTextContent('$69,800.01')
    expect(within(hero).getByRole('meter', { name: 'Margin ratio' })).toHaveAttribute('aria-valuenow', '18')
    expect(hero).toHaveTextContent('18.2% · liquidated at 100%')
    expect(hero).not.toHaveTextContent('2× limit')
    expect(within(hero).queryByRole('alert')).toBeNull()

    const card = screen.getByRole('heading', { name: 'Margin and funding' }).closest('.card') as HTMLElement
    expect(card).toHaveTextContent('Nothing connects to the exchange.')
    expect(card).toHaveTextContent(/Funding since the reset: ▼down \$12\.50 at PopDEX’s hourly rates/)
    expect(await within(card).findByText(fx.perpRules.estimates[1])).toBeInTheDocument()
    expect(payments).not.toHaveBeenCalled() // read when opened
    await user.click(within(card).getByText('Latest funding payments'))
    expect(await within(card).findByRole('list', { name: 'Funding payments' })).toHaveTextContent(/NVDA 2,000 long at \$200\.00, \+0\.0013%\/h/)
    expect(await screen.findByText('Liquidation')).toBeInTheDocument() // the trade's source
    expect(await screen.findByText('Funding')).toBeInTheDocument() // P&L by source
  })

  it('warns close to liquidation, and says what could not be priced or charged', async () => {
    await open(perpWith({ marginRatioPct: 82.4, fundingMissedHours: 3 }))
    const hero = screen.getByRole('region', { name: 'Account summary' })
    expect(within(hero).getByRole('alert')).toHaveTextContent('Close to liquidation. At 100% every position is closed at the market price.')
    expect(screen.getByText(/3 position-hours had no rate or came more than 7 days late/)).toBeInTheDocument()
  })

  it('says that liquidation is paused, why and since when, and claims no limit meanwhile', async () => {
    await open(perpWith({ marginRatioPct: 82.4, unpriced: ['NVDA'], liquidationPaused: { symbols: ['BTC', 'NVDA'], since: '2026-12-24T15:00:00Z' } }))
    const hero = screen.getByRole('region', { name: 'Account summary' })
    expect(hero).toHaveTextContent('82.4% · liquidation paused')
    expect(hero).toHaveTextContent('this ratio may be wrong')
    expect(within(hero).queryByRole('alert')).toBeNull()
    const said = screen.getByText(/^Liquidation is paused since Dec 24/).closest('[role=alert]')
    expect(said).toHaveTextContent('nothing in this account is liquidated, even where a real exchange would do it')
    expect(said).toHaveTextContent('There is no live price for NVDA. The figures here count it at its entry price')
    expect(said).toHaveTextContent('BTC is halted, so its price is old. You can still close it at the last price.')
  })
})

describe('choosing the rules at a reset', () => {
  const dialog = () => screen.getByRole('dialog', { name: /Reset to a fresh/ })

  it('switches a standard account to perp exchange rules', async () => {
    const reset = vi.spyOn(api, 'resetPortfolio').mockResolvedValue({ portfolio: { ...fx.flatPerpPortfolio, revision: 2 } })
    const { user } = await open(fx.portfolio)
    expect(screen.queryByRole('heading', { name: 'Margin and funding' })).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Reset portfolio' }))
    expect(within(dialog()).getByRole('radio', { name: /^Standard/ })).toBeChecked()
    await user.click(within(dialog()).getByRole('radio', { name: /^Perp exchange rules/ }))
    await user.click(within(dialog()).getByRole('button', { name: 'Reset portfolio' }))
    expect(reset).toHaveBeenCalledWith('perp')
    expect(await screen.findByRole('heading', { name: 'Margin and funding' })).toBeInTheDocument()
  })

  it('keeps the current rules when they are left alone, also after a cancelled pick', async () => {
    const reset = vi.spyOn(api, 'resetPortfolio').mockResolvedValue({ portfolio: { ...fx.flatPerpPortfolio, revision: 2 } })
    const { user } = await open(fx.perpPortfolio)
    await user.click(screen.getByRole('button', { name: 'Reset portfolio' }))
    await user.click(within(dialog()).getByRole('radio', { name: /^Standard/ }))
    await user.click(within(dialog()).getByRole('button', { name: 'Cancel' }))
    await user.click(screen.getByRole('button', { name: 'Reset portfolio' }))
    expect(within(dialog()).getByRole('radio', { name: /^Perp exchange rules/ })).toBeChecked()
    await user.click(within(dialog()).getByRole('button', { name: 'Reset portfolio' }))
    await waitFor(() => expect(reset).toHaveBeenCalledWith(undefined))
  })
})
