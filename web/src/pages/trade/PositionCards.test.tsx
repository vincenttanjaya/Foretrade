import { screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Position } from '../../lib/types'
import * as fx from '../../test/fixtures'
import { renderPage, stubSession } from '../../test/utils'
import { PositionsTable } from './tables'

const phone = () => vi.stubGlobal('matchMedia', (query: string) => ({ matches: /width < /.test(query), addEventListener() {}, removeEventListener() {} }))
afterEach(() => vi.unstubAllGlobals())

const perp = (over: Partial<Position> = {}, terms: Partial<NonNullable<Position['perp']>> = {}): Position => ({
  symbol: 'NVDA', qty: 10, avgPrice: 180, markPrice: 200, marketValue: 2000, unrealizedPnl: 200, unrealizedPnlPct: 11.1, stopLoss: null, takeProfit: null,
  perp: { leverage: 20, liquidationPrice: 172, funding: 0, ...terms } as NonNullable<Position['perp']>, ...over,
})
const show = (p: Position, onClose = vi.fn()) => {
  phone()
  stubSession()
  return { onClose, ...renderPage(<PositionsTable positions={[p]} closing={null} onClose={onClose} empty="none" />) }
}

describe('a position on a phone', () => {
  it('is a card that says the result and how far the liquidation is', async () => {
    show(perp())
    const card = await screen.findByRole('listitem', { name: 'NVDA long' })
    expect(screen.queryByRole('table')).toBeNull()
    expect(card).toHaveTextContent('Long · 20×')
    expect(card).toHaveTextContent('$200.00')
    expect(card).toHaveTextContent('Liquidation 14.0% away at $172.00.')
    expect(card).toHaveTextContent('No stop set. Only you, or the liquidation, would close this.')
  })

  it.each([
    ['a long', perp({ stopLoss: 170 }), true],
    ['a long', perp({ stopLoss: 175 }), false],
    ['a short', perp({ qty: -10, stopLoss: 215 }, { liquidationPrice: 210 }), true],
    ['a short', perp({ qty: -10, stopLoss: 205 }, { liquidationPrice: 210 }), false],
  ])('warns when the stop of %s lies beyond its liquidation', async (_, p, late) => {
    show(p)
    const card = await screen.findByRole('listitem')
    expect(within(card).queryAllByText(/Liquidation comes before this stop/)).toHaveLength(late ? 1 : 0)
  })

  it('never calls an unknown liquidation safe, only that this price alone does not cause it', async () => {
    show(perp({}, { liquidationPrice: null }))
    expect(await screen.findByRole('listitem')).toHaveTextContent('No NVDA price alone liquidates the account.')
  })

  it('says the liquidation is not known while a price of the account is missing, on a wide screen too', async () => {
    const held = perp()
    const session = () => stubSession({ portfolio: { ...fx.portfolio, positions: [held], perp: { ...fx.perpPortfolio.perp!, liquidationPaused: { symbols: ['TSLA'], since: null }, unpriced: ['TSLA'] } } })
    phone()
    session()
    const card = renderPage(<PositionsTable positions={[held]} closing={null} onClose={vi.fn()} empty="none" under={() => 'said below'} />)
    expect(await screen.findByText(/Where it would be liquidated is not known/)).toBeInTheDocument()
    expect(screen.getByRole('listitem')).not.toHaveTextContent('$172.00')
    expect(screen.getByText('said below')).toBeInTheDocument()
    card.unmount()

    vi.unstubAllGlobals()
    renderPage(<PositionsTable positions={[held]} closing={null} onClose={vi.fn()} empty="none" />)
    expect(await screen.findByText('unknown')).toBeInTheDocument()
    expect(screen.queryByText('$172.00')).toBeNull()
  })

  it('says so when its price has stopped moving', async () => {
    show(perp({ stopped: true }))
    expect(await screen.findByRole('listitem')).toHaveTextContent('This price has stopped moving, so the figures here may be wrong.')
  })

  it('closes on the second tap only', async () => {
    const { user, onClose } = show(perp())
    await user.click(await screen.findByRole('button', { name: 'Close NVDA position at market' }))
    expect(onClose).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Keep it' }))
    await user.click(screen.getByRole('button', { name: 'Close NVDA position at market' }))
    await user.click(screen.getByRole('button', { name: 'Close now' }))
    expect(onClose).toHaveBeenCalledExactlyOnceWith('NVDA')
  })
})
