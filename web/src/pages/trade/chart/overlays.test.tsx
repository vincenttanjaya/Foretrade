import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../../lib/api'
import { ThemeProvider } from '../../../lib/theme'
import type { Candle } from '../../../lib/types'
import { charts, PriceScaleMode } from '../../../test/chart'
import { CandleChart } from '../CandleChart'
import { eventsByBar, markersOf, type ChartEvent } from './events'

const T0 = 1_759_363_200
const bars = (n: number, c = 100, t0 = T0): Candle[] => Array.from({ length: n }, (_, i) => ({ t: t0 + i * 3600, o: c + i, h: c + i + 1, l: c + i - 1, c: c + i, v: 5 }))
const lines = () => charts.at(-1)!.series.filter((s) => s.type === 'Line')
const show = (events?: ChartEvent[]) =>
  render(<ThemeProvider><CandleChart symbol="NVDA" pair="xyz:NVDA" venue="hyperliquid" interval="1h" onInterval={() => {}} lines={[]} events={events} /></ThemeProvider>)
const tool = (name: string) => within(screen.getByRole('group', { name: 'Chart tools' })).getByRole('button', { name })

beforeEach(() => {
  charts.length = 0
  vi.spyOn(api, 'candles').mockImplementation(async (symbol, _iv, _n, _s, _c, before) => ({ candles: before ? [] : symbol === 'NVDA' ? bars(60) : bars(30, 5000, T0 + 30 * 3600) }))
})

describe('indicators', () => {
  it('adds each asked for in its own pane and takes it off again', async () => {
    const user = userEvent.setup()
    show()
    await waitFor(() => expect(lines()[0].setData).toHaveBeenLastCalledWith(expect.arrayContaining([expect.anything()])))
    expect(screen.queryByRole('button', { name: 'Draw' })).not.toBeInTheDocument() // the trading tools come with `tools`
    await user.click(tool('Indicators'))
    await user.click(screen.getByRole('checkbox', { name: 'RSI' }))
    await user.click(screen.getByRole('checkbox', { name: 'MACD' }))
    const added = charts.at(-1)!.addSeries.mock.calls.slice(-4) as unknown as [string, { priceScaleId: string }, number][]
    expect(added.map(([type, o, pane]) => [type, o.priceScaleId, pane])).toEqual([['Line', 'rsi', 1], ['Histogram', 'macd', 2], ['Line', 'macd', 2], ['Line', 'macd', 2]])
    expect(screen.getByText(/^RSI 14 100\.0$/)).toBeInTheDocument() // every bar rose
    await user.click(screen.getByRole('checkbox', { name: 'MACD' }))
    expect(lines()).toHaveLength(3) // the two averages and RSI
  })

  it('works the average out again over a typed length, and keeps the last good one while it is half typed', async () => {
    const user = userEvent.setup()
    show()
    await user.click(tool('Indicators'))
    const length = screen.getAllByRole('spinbutton', { name: 'Bars' })[0]
    await user.clear(length)
    await user.type(length, '5')
    expect(screen.getByRole('button', { name: 'SMA 5' })).toBeInTheDocument()
    await waitFor(() => expect(lines()[0].setData.mock.lastCall![0]).toHaveLength(56))
    expect(lines()[0].setData.mock.lastCall![0][0]).toEqual({ time: T0 + 4 * 3600, value: 102 })
    await user.clear(length)
    expect(length).toBeInvalid()
    expect(screen.getByRole('button', { name: 'SMA 5' })).toBeInTheDocument()
  })
})

it('compares with another symbol on a percentage axis, from its first bar on', async () => {
  const user = userEvent.setup()
  show()
  await waitFor(() => expect(lines()[0].setData).toHaveBeenLastCalledWith(expect.arrayContaining([expect.anything()])))
  await user.click(tool('Compare'))
  await user.selectOptions(screen.getByRole('combobox', { name: 'Compare NVDA with' }), 'BTC')
  await waitFor(() => expect(lines()).toHaveLength(3))
  expect(lines()[2].setData.mock.lastCall![0]).toHaveLength(30)
  expect(vi.mocked(api.candles).mock.calls.filter(([s]) => s === 'BTC').map((c) => c[4])).not.toContain('original') // the API refuses it for anything but a listed stock
  const modes = charts.at(-1)!.priceScale.mock.results.flatMap((r) => r.value.applyOptions.mock.calls).map(([o]) => o.mode).filter((m) => m != null)
  expect(modes.at(-1)).toBe(PriceScaleMode.Percentage)
  await user.selectOptions(screen.getByRole('combobox', { name: 'Compare NVDA with' }), '')
  await waitFor(() => expect(lines()).toHaveLength(2))
})

describe('events', () => {
  const buy = (h: number, text = 'Bought'): ChartEvent => ({ t: T0 + h * 3600 + 120, kind: 'buy', text })
  it('go on the bar that holds them, one marker for several of a kind, in time order', () => {
    const cs = bars(10)
    const byBar = eventsByBar([buy(5), buy(5), buy(2), { ...buy(5), kind: 'earnings' }, buy(-3), buy(40)], cs, 3600)
    expect([...byBar.keys()].sort()).toEqual([2, 5])
    expect(markersOf(byBar, cs, (c) => c).map((m) => [m.time, m.text, m.position])).toEqual([
      [cs[2].t, 'Buy', 'belowBar'], [cs[5].t, 'Buy ×2', 'belowBar'], [cs[5].t, 'Earnings', 'aboveBar'],
    ])
  })
  it('are drawn once the bars are in', async () => {
    show([buy(5)])
    await waitFor(() => expect(charts.at(-1)!.series.find((s) => s.type === 'Candlestick')!.markers).toMatchObject([{ text: 'Buy' }]))
  })
})
