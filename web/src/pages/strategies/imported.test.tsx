import { cleanup, fireEvent, screen, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError } from '../../lib/api'
import type { Strategy } from '../../lib/types'
import * as fx from '../../test/fixtures'
import { currentPath, renderPage, stubSession } from '../../test/utils'
import { scriptProblem } from './imported'
import { StrategiesPage } from './StrategiesPage'
import { StrategyDetailPage } from './StrategyDetailPage'

const SCRIPT = '//@version=6\nindicator("Trend Signals", overlay = true)\nplotshape(ta.change(dir) < 0, "Buy")\n'

beforeEach(() => {
  stubSession()
  vi.spyOn(api, 'strategies').mockResolvedValue({ strategies: [] })
  vi.spyOn(api, 'autopilots').mockResolvedValue({ autopilots: [] })
})

async function openImport() {
  const { user } = renderPage(<StrategiesPage />, { route: '/strategies', path: '/strategies', routes: { '/strategies/:id': <StrategyDetailPage /> } })
  await user.click(screen.getByRole('button', { name: 'Paste a script' }))
  return { user, box: screen.getByRole('textbox', { name: 'Paste a script' }) }
}

const detail = (s: Strategy) => {
  vi.spyOn(api, 'strategy').mockResolvedValue({ strategy: s })
  return renderPage(<StrategyDetailPage />, { route: `/strategies/${s.id}`, path: '/strategies/:id' })
}

describe('Paste a script', () => {
  it('sends the script as pasted, with the market and interval, and shows what came over', async () => {
    const gen = vi.spyOn(api, 'generateStrategy').mockResolvedValue({ strategy: fx.importedStrategy(), credits: fx.credits })
    const { user, box } = await openImport()
    const go = screen.getByRole('button', { name: /Import & backtest/ })
    expect(go).toBeDisabled()
    expect(screen.getByText(/Only open-source scripts show their code/)).toBeInTheDocument()
    expect(screen.queryByText('Try an example')).toBeNull()

    fireEvent.change(box, { target: { value: SCRIPT } })
    await user.selectOptions(screen.getByRole('combobox', { name: 'Market' }), 'NVDA')
    await user.selectOptions(screen.getByRole('combobox', { name: 'Interval' }), '1h')
    await user.click(go)
    expect(gen).toHaveBeenCalledWith({ script: SCRIPT, symbol: 'NVDA', interval: '1h' })

    expect(await screen.findByRole('heading', { level: 1, name: 'SuperTrend Flip' })).toBeInTheDocument()
    expect(currentPath()).toBe('/strategies/imp1')
    const card = screen.getByRole('region', { name: 'Imported script' })
    expect(card).toHaveTextContent('Buy label when the SuperTrend turns up (opens a long)')
    expect(card).toHaveTextContent('Simplified or left outThe daily trend filter is dropped')
    expect(card).toHaveTextContent('Mozilla Public License 2.0')
    expect(screen.getByText('Imported from').parentElement).toHaveTextContent('Pine script “Trend Signals” by script_author')
    expect(screen.queryByText('You asked')).toBeNull()
    expect(screen.getByText('Enter long when price crosses above SuperTrend(10, 3).')).toBeInTheDocument()
  })

  it('says why a script cannot be imported and keeps it in the box', async () => {
    vi.spyOn(api, 'generateStrategy').mockRejectedValue(new ApiError(400, 'bad_request', 'That is a link, and Foretrade does not open script pages.'))
    const { user, box } = await openImport()
    fireEvent.change(box, { target: { value: 'https://www.tradingview.com/script/AbCd1234/' } })
    await user.click(screen.getByRole('button', { name: /Import & backtest/ }))
    expect(await screen.findByRole('alert')).toHaveTextContent('That is a link')
    expect(box).toHaveValue('https://www.tradingview.com/script/AbCd1234/')
    fireEvent.change(box, { target: { value: SCRIPT } })
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('never cuts a long script: it refuses one over 40 KB without a request', async () => {
    const gen = vi.spyOn(api, 'generateStrategy')
    const { user, box } = await openImport()
    const long = SCRIPT + '// é\n'.repeat(9000) // 6 bytes a line
    expect(box).not.toHaveAttribute('maxlength')
    fireEvent.change(box, { target: { value: long } })
    expect(box).toHaveValue(long)
    expect(screen.getByText(/^53\/40 KB/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /Import & backtest/ }))
    expect(await screen.findByRole('alert')).toHaveTextContent('The script is 53 KB; the limit is 40 KB.')
    expect(gen).not.toHaveBeenCalled()
    expect(scriptProblem('x'.repeat(40 * 1024))).toBeNull()
    expect(scriptProblem('x'.repeat(40 * 1024 + 1))).toContain('41 KB')
  })
})

describe('Signal now', () => {
  it.each<[Strategy['signal'], string]>([
    [{ side: 'long', since: '2026-10-01T16:00:00Z', asOf: '2026-10-02T08:00:00Z' }, 'Signal nowLongsince 2026-10-01 16:00 UTCRead on the 4h bar that closed 2026-10-02 08:00 UTC.'],
    [{ side: 'short', since: '2026-10-02T08:00:00Z', asOf: '2026-10-02T08:00:00Z' }, 'Signal nowShortsince 2026-10-02 08:00 UTC'],
    [{ side: 'flat', since: null, asOf: '2026-10-02T08:00:00Z' }, 'Signal nowFlatfor the whole history: no entry has fired'],
    [null, 'Signal nowUnavailable'],
  ])('%j', async (signal, text) => {
    detail(fx.strategy({ signal }))
    expect(await screen.findByRole('region', { name: 'Signal now' })).toHaveTextContent(text)
    expect(screen.queryByRole('region', { name: 'Imported script' })).toBeNull()
  })

  it('tells the owner that an autopilot starts flat, unless one runs', async () => {
    detail(fx.importedStrategy())
    const line = await screen.findByRole('region', { name: 'Signal now' })
    expect(within(line).getByText(/An autopilot started now begins flat/)).toBeInTheDocument()
    cleanup()
    vi.mocked(api.autopilots).mockResolvedValue({ autopilots: [fx.autopilot({ strategyId: 'imp1' })] })
    detail(fx.importedStrategy())
    await screen.findByRole('region', { name: /^Autopilot/ })
    expect(screen.queryByText(/An autopilot started now begins flat/)).toBeNull()
  })

  it('follows the signal and stops, and says when it could not', async () => {
    const watch = vi.spyOn(api, 'watchStrategy').mockRejectedValueOnce(new ApiError(409, 'conflict', 'You are following 20 signals. Stop following one first.'))
      .mockResolvedValue({ watching: true, signal: { side: 'long', since: null, asOf: '2026-10-02T08:00:00Z' } })
    const unwatch = vi.spyOn(api, 'unwatchStrategy').mockResolvedValue(undefined)
    const { user } = detail(fx.strategy({ signal: { side: 'long', since: '2026-10-01T16:00:00Z', asOf: '2026-10-02T08:00:00Z' }, watching: false }))
    const button = await screen.findByRole('button', { name: 'Notify me when it changes', pressed: false })
    await user.click(button)
    expect(await screen.findByText('You are following 20 signals. Stop following one first.')).toBeInTheDocument()
    await user.click(button)
    expect(await screen.findByRole('button', { name: 'Notifying you', pressed: true })).toBeInTheDocument()
    expect(screen.getByText(/^You will hear when SOL turns long, short or flat/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Notifying you' }))
    expect(await screen.findByRole('button', { name: 'Notify me when it changes' })).toBeInTheDocument()
    expect(watch).toHaveBeenCalledTimes(2)
    expect(unwatch).toHaveBeenCalledOnce()
  })

  it('is left out of payloads that never had one', async () => {
    detail(fx.strategy())
    await screen.findByRole('heading', { level: 1, name: 'SOL EMA cross' })
    expect(screen.queryByRole('region', { name: 'Signal now' })).toBeNull()
  })
})
