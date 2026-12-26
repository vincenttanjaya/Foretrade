import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../../lib/api'
import { scans, type ScanRow, type StrategyScan } from '../../lib/scan'
import type { Strategy } from '../../lib/types'
import * as fx from '../../test/fixtures'
import { renderPage, stubSession } from '../../test/utils'
import { ScanCard } from './scan'

const row = (over: Partial<ScanRow>): ScanRow => ({
  symbol: 'NVDA', name: 'NVIDIA', side: 'flat', since: null, asOf: '2026-12-25T08:00:00Z', price: 180, movePct: null, totalReturnPct: 12.5,
  buyHoldReturnPct: 30, maxDrawdownPct: 9, winRatePct: 40, trades: 11, shortSample: false, watching: false, ...over,
})
const scan = (over: Partial<StrategyScan> = {}): StrategyScan => ({
  id: 'scan1', strategyId: 's1', name: 'SOL EMA cross', interval: '4h', group: 'us', status: 'done', total: 3,
  rows: [row({ side: 'long', since: '2026-12-24T08:00:00Z', movePct: 2.4 }), row({ symbol: 'TSLA', name: 'Tesla', trades: 0, totalReturnPct: 0 })],
  failed: [{ symbol: 'AAPL', reason: 'Its prices could not be read.' }],
  read: ['Of 2 markets, the rules are long on 1, short on 0 and out of 1.', 'With 2 markets tried, the best one can look good by luck alone: expect less from it than its past shows.'],
  createdAt: new Date().toISOString(), finishedAt: new Date().toISOString(), ...over,
})

function Page({ initial }: { initial: Strategy }) {
  const [s, setS] = useState(initial)
  return <ScanCard s={s} onChange={setS} />
}
const show = (over: Partial<Strategy> = {}) => renderPage(<Page initial={fx.strategy(over)} />)

beforeEach(() => stubSession())
afterEach(() => vi.useRealTimers())

describe('ScanCard', () => {
  it('starts a scan, shows how far it is, and polls until it is done', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    vi.spyOn(scans, 'latest').mockResolvedValue(null)
    const start = vi.spyOn(scans, 'start').mockResolvedValue(scan({ status: 'running', total: 51, rows: [], failed: [], read: [], finishedAt: null }))
    const get = vi.spyOn(scans, 'get').mockResolvedValueOnce(scan({ status: 'running', total: 51, read: [], finishedAt: null })).mockResolvedValue(scan())
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
    show()
    await user.click(screen.getByRole('button', { name: 'Asian stocks' }))
    await user.click(screen.getByRole('button', { name: 'Scan' }))
    expect(start).toHaveBeenCalledWith('s1', 'asia')
    expect(await screen.findByRole('progressbar')).toHaveAttribute('aria-valuemax', '51')
    expect(await screen.findByText(/3 of 51/)).toBeInTheDocument() // partial results, before it is done
    expect(screen.getByRole('link', { name: 'Open the NVDA chart' })).toHaveAttribute('href', '/trade/NVDA')
    expect(screen.queryByText(/^Of 2 markets/)).toBeNull()

    await act(() => vi.advanceTimersByTimeAsync(2000))
    expect(await screen.findByText(/^Of 2 markets, the rules are long on 1/)).toBeInTheDocument()
    expect(screen.queryByRole('progressbar')).toBeNull()
    const calls = get.mock.calls.length
    await act(() => vi.advanceTimersByTimeAsync(6000))
    expect(get).toHaveBeenCalledTimes(calls) // done: nothing more to ask
  })

  it('shows the last scan: signals first, the flat ones folded, and what could not be read by name', async () => {
    vi.spyOn(scans, 'latest').mockResolvedValue(scan({ status: 'stopped', total: 9 }))
    show()
    const now = await screen.findByRole('list', { name: 'Long or short now' })
    expect(within(now).getAllByRole('listitem')).toHaveLength(1)
    expect(now).toHaveTextContent('+2.4% its way')
    expect(now).toHaveTextContent('Before: +12.5%, holding +30.0%, 11 trades')
    expect(screen.getByText('Out of 1 for now')).toBeInTheDocument()
    expect(screen.getByRole('list', { name: 'Flat now', hidden: true })).toHaveTextContent('Never traded here')
    expect(screen.getByText('AAPL').closest('li')).toHaveTextContent('AAPL. Its prices could not be read.')
    expect(screen.getByText(/It stopped after 3 of 9/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'US stocks' })).toHaveAttribute('aria-pressed', 'true')
  })

  it('sets each past beside random dates, and marks what goes beyond luck', async () => {
    vi.spyOn(scans, 'latest').mockResolvedValue(
      scan({
        rows: [row({ side: 'long', betterThanPct: 99.2 }), row({ symbol: 'MU', name: 'Micron', side: 'long', trades: 6, betterThanPct: null }), row({ symbol: 'AMD', name: 'AMD', side: 'long' })],
        chance: { runs: 400, markets: 2, bestPct: 9, highPct: 20, topPct: 12.5, standOut: ['NVDA'] },
      }),
    )
    show()
    const [nvda, mu, amd] = within(await screen.findByRole('list', { name: 'Long or short now' })).getAllByRole('listitem')
    expect(nvda).toHaveTextContent('better than 99% of random dates')
    expect(within(nvda).getByText('Beyond luck')).toBeInTheDocument()
    expect(mu).toHaveTextContent('6 trades, too few to tell luck from skill')
    expect(amd).not.toHaveTextContent(/luck|random/) // read before it was measured
  })

  it('follows a market from its row and stops from the list', async () => {
    vi.spyOn(scans, 'latest').mockResolvedValue(scan())
    const follow = vi.spyOn(scans, 'follow').mockResolvedValue({ watching: true, signal: { side: 'long', since: null, asOf: '' } })
    const unfollow = vi.spyOn(scans, 'unfollow').mockResolvedValue()
    const user = userEvent.setup()
    show({ follows: ['ETH'] })
    const bell = await screen.findByRole('button', { name: 'Notify me when NVDA changes' })
    await user.click(bell)
    expect(follow).toHaveBeenCalledWith('s1', 'NVDA')
    await waitFor(() => expect(bell).toHaveAttribute('aria-pressed', 'true'))
    await user.click(screen.getByRole('button', { name: 'Stop following NVDA' }))
    expect(unfollow).toHaveBeenCalledWith('s1', 'NVDA')
    await waitFor(() => expect(bell).toHaveAttribute('aria-pressed', 'false'))
    expect(screen.queryByRole('button', { name: 'Stop following NVDA' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Stop following ETH' })).toBeInTheDocument()
  })

  it('says why a scan did not start', async () => {
    vi.spyOn(scans, 'latest').mockRejectedValue(new ApiError(502, 'upstream', 'down'))
    vi.spyOn(scans, 'start').mockRejectedValue(new ApiError(409, 'conflict', 'A scan is still running. Wait for it, or stop it first.'))
    show()
    await userEvent.setup().click(screen.getByRole('button', { name: 'Scan' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('A scan is still running')
  })
})
