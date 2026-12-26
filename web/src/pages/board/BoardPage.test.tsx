import { screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Board } from '../../lib/board'
import { boardRow } from '../../test/board'
import { currentPath, renderPage, stubSession } from '../../test/utils'
import { BoardPage } from './BoardPage'

let answer: () => Response
const ok = (b: Partial<Board>) => () =>
  Response.json({
    rows: [
      boardRow(),
      boardRow({ symbol: 'NVDA@BINANCE', venue: 'binance-futures', volumeUsd: 9e8, liquidationPct: 1.5, paper: true }),
      boardRow({ symbol: 'JP225', name: 'Japan 225 (perp)', kind: 'index', region: 'asia', volumeUsd: null, basisPct: null, session: 'open', why: { volumeUsd: 'PopDEX didn’t give this number.', basisPct: 'There is no stock price to compare it with here.' } }),
    ],
    venues: [{ venue: 'popdex', name: 'PopDEX', ok: true, message: '' }],
    at: '2026-10-13T03:00:00Z',
    reading: 0,
    ...b,
  })
beforeEach(() => {
  answer = ok({})
  vi.stubGlobal('fetch', async () => answer())
  stubSession()
})
const rows = async () => within(await screen.findByRole('table')).getAllByRole('rowheader').map((th) => within(th).getByRole('link').getAttribute('href'))

describe('BoardPage', () => {
  it('lists every perp, sorts by a column and keeps the choice in the address', async () => {
    const { user } = renderPage(<BoardPage />, { route: '/board', path: '/board' })
    expect(await rows()).toEqual(['/trade/NVDA%40BINANCE', '/trade/NVDA', '/trade/JP225']) // by volume, the unknown last
    await user.click(screen.getByRole('button', { name: /^Liquidation at max/ }))
    expect(await rows()).toEqual(['/trade/JP225', '/trade/NVDA', '/trade/NVDA%40BINANCE'])
    await user.click(screen.getByRole('button', { name: /^Liquidation at max/ }))
    expect((await rows())[0]).toBe('/trade/NVDA%40BINANCE')
    expect(currentPath()).toBe('/board?sort=room&order=low')
    expect(screen.getByRole('columnheader', { name: /^Liquidation at max/ })).toHaveAttribute('aria-sort', 'ascending')
  })

  it('says why a number is unknown and never shows a zero for it', async () => {
    renderPage(<BoardPage />, { route: '/board' })
    const row = within(await screen.findByRole('table')).getByRole('row', { name: /JP225/ })
    expect(within(row).getByTitle('PopDEX didn’t give this number.')).toHaveTextContent('—')
    expect(within(row).getByText('Unknown. There is no stock price to compare it with here.')).toBeInTheDocument()
    const card = screen.getAllByRole('listitem').find((li) => li.textContent?.includes('Japan 225'))!
    expect(within(card).getByText('Why some are unknown')).toBeInTheDocument()
  })

  it('filters, and says so when nothing is left', async () => {
    const { user } = renderPage(<BoardPage />, { route: '/board?mine=1' })
    expect(await rows()).toEqual(['/trade/NVDA%40BINANCE'])
    await user.click(screen.getByRole('button', { name: 'Open now' }))
    expect(screen.getByText('Nothing you hold or watch is in this list.')).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Clear filters' }))
    expect(await rows()).toHaveLength(3)
    await user.type(screen.getByRole('searchbox', { name: 'Search perps' }), 'japan')
    await waitFor(async () => expect(await rows()).toEqual(['/trade/JP225']))
  })

  it('names the exchange that can’t be read, and offers another try when nothing can', async () => {
    answer = ok({ venues: [{ venue: 'binance-futures', name: 'Binance', ok: false, message: 'Binance does not serve this server’s location.' }], reading: 2 })
    renderPage(<BoardPage />, { route: '/board' })
    expect(await screen.findByText('Binance does not serve this server’s location.')).toBeVisible()
    expect(screen.getByText(/^Past days are still being read for 2 of 3\./)).toBeVisible()
  })

  it('offers another try when the board can’t be read', async () => {
    answer = () => Response.json({ error: { code: 'internal', message: 'Something broke.' } }, { status: 500 })
    const { user } = renderPage(<BoardPage />, { route: '/board' })
    const again = await screen.findByRole('button', { name: 'Try again' })
    answer = ok({})
    await user.click(again)
    expect(await rows()).toHaveLength(3)
  })
})
