import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError } from '../../../lib/api'
import * as client from '../../../lib/chartnotes'
import type { Drawing } from '../../../lib/chartnotes'
import type { Candle, Portfolio } from '../../../lib/types'
import { charts } from '../../../test/chart'
import * as fx from '../../../test/fixtures'
import { renderPage, stubSession } from '../../../test/utils'
import { TradePage } from '../TradePage'

// SOL trades at 150. In the fake chart a price is its own y in a 400 px pane, and a bar is 10 px wide, the first at x 0:
// so a pointer at y 140 is at $140. The user is long 10 SOL from 148, stop 140, target 165.
const T0 = 1_759_363_200
const candles: Candle[] = Array.from({ length: 30 }, (_, i) => ({ t: T0 + i * 3600, o: 149, h: 152, l: 147, c: 150, v: 5 }))
const sol = { ...fx.position, symbol: 'SOL', qty: 10, avgPrice: 148, markPrice: 150, marketValue: 1500, unrealizedPnl: 20, unrealizedPnlPct: 1.35, stopLoss: 140, takeProfit: 165 }
const holding = (over: Partial<typeof sol> = {}): Portfolio => ({ ...fx.portfolio, positions: [{ ...sol, ...over }], revision: 2 })

const drawings = { list: vi.spyOn(client.chartnotes, 'list'), save: vi.spyOn(client.chartnotes, 'save'), remove: vi.spyOn(client.chartnotes, 'remove') }
const candleSeries = () => charts.at(-1)!.series.find((s) => s.type === 'Candlestick')!
const guides = () => candleSeries().createPriceLine.mock.results.map((r) => r.value.options).filter((o) => o.lineWidth === 2)

async function open(portfolio: Portfolio = holding()) {
  stubSession({ portfolio })
  const r = renderPage(<TradePage />, { route: '/trade/SOL', path: '/trade/:symbol' })
  if (portfolio.positions.length) await screen.findByRole('button', { name: /^Target at \$/ })
  await waitFor(() => expect(candleSeries().setData).toHaveBeenCalledWith(expect.arrayContaining([expect.anything()])))
  return r
}
/** A pointer over the chart: the host has no size in jsdom, so its top left is 0, 0. */
const at = (y: number, x = 0, pointerType = 'mouse') => ({ clientX: x, clientY: y, button: 0, pointerId: 1, pointerType })
const tap = (x: number, y: number) =>
  act(() => charts.at(-1)!.subscribeClick.mock.calls.forEach((c) => c[0]({ point: { x, y }, paneIndex: 0, seriesData: new Map() })))
const tool = (name: string) => within(screen.getByRole('group', { name: 'Chart tools' })).getByRole('button', { name })

beforeEach(() => {
  charts.length = 0
  localStorage.clear()
  vi.spyOn(api, 'candles').mockResolvedValue({ candles })
  vi.spyOn(api, 'trades').mockResolvedValue({ trades: [] })
  vi.spyOn(api, 'alerts').mockResolvedValue({ alerts: [] })
  drawings.list = vi.spyOn(client.chartnotes, 'list').mockResolvedValue({ drawings: [] })
  drawings.save = vi.spyOn(client.chartnotes, 'save').mockImplementation(async (d) => ({ drawing: d }))
  drawings.remove = vi.spyOn(client.chartnotes, 'remove').mockResolvedValue(undefined)
})

describe('moving a level', () => {
  it('drags the stop with the mouse, says what it costs, and moves it once confirmed', async () => {
    const set = vi.spyOn(api, 'setProtection').mockResolvedValue({ portfolio: { ...holding({ stopLoss: 144 }), revision: 3 } })
    const { user } = await open()
    const chip = screen.getByRole('button', { name: /^Stop at \$140\.00, risk \$80\.00/ })
    fireEvent.pointerDown(chip, at(140))
    fireEvent.pointerMove(chip, at(142))
    fireEvent.pointerMove(chip, at(144))
    expect(guides().at(-1)).toMatchObject({ price: 144 }) // a line follows; the stop itself has not moved
    fireEvent.pointerUp(chip, at(144))
    fireEvent.click(chip) // the click a browser sends after the drag must not undo it
    expect(set).not.toHaveBeenCalled()
    const bar = screen.getByRole('group', { name: 'Stop level' })
    expect(bar).toHaveTextContent('Move stop to $144.00, risk $40.00?')
    expect(bar).toHaveTextContent('-4.00% from the price')
    await user.click(within(bar).getByRole('button', { name: 'Move stop' }))
    expect(set).toHaveBeenCalledExactlyOnceWith('SOL', { stopLoss: 144 })
    expect(await screen.findByText('Stop moved to $144.00 (paper)')).toBeInTheDocument()
    expect(screen.queryByRole('group', { name: 'Stop level' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^Stop at \$144\.00/ })).toBeInTheDocument()
  })

  it('does not move on a finger over the label: it takes a tap, then the handle', async () => {
    await open()
    const chip = screen.getByRole('button', { name: /^Stop at/ })
    fireEvent.pointerDown(chip, at(140, 0, 'touch'))
    fireEvent.pointerMove(chip, at(100, 0, 'touch')) // the page is being scrolled
    fireEvent.pointerCancel(chip, at(100, 0, 'touch'))
    expect(guides()).toEqual([])
    expect(screen.queryByRole('slider', { name: 'Stop price' })).not.toBeInTheDocument()

    fireEvent.click(chip)
    const handle = screen.getByRole('slider', { name: 'Stop price' })
    fireEvent.pointerDown(handle, at(143, 380, 'touch')) // 3 px off the line: it does not jump to the finger
    fireEvent.pointerMove(handle, at(148, 380, 'touch'))
    fireEvent.pointerUp(handle, at(148, 380, 'touch'))
    expect(screen.getByRole('group', { name: 'Stop level' })).toHaveTextContent('Move stop to $145.00')
  })

  it('puts the level back when the drag is cancelled, or on Cancel', async () => {
    const set = vi.spyOn(api, 'setProtection')
    const { user } = await open()
    const chip = screen.getByRole('button', { name: /^Stop at/ })
    fireEvent.pointerDown(chip, at(140))
    fireEvent.pointerMove(chip, at(130))
    fireEvent.pointerCancel(chip, at(130))
    expect(screen.getByRole('group', { name: 'Stop level' })).toHaveTextContent('Stop $140.00')
    fireEvent.pointerDown(chip, at(140))
    fireEvent.pointerMove(chip, at(130))
    fireEvent.pointerUp(chip, at(130))
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('group', { name: 'Stop level' })).not.toBeInTheDocument()
    expect(set).not.toHaveBeenCalled()
  })

  it('refuses a stop on the wrong side of the price, and takes a typed one', async () => {
    const set = vi.spyOn(api, 'setProtection').mockRejectedValue(new ApiError(400, 'bad_request', 'The stop must be below the price.'))
    const { user } = await open()
    await user.click(screen.getByRole('button', { name: /^Stop at/ }))
    const bar = screen.getByRole('group', { name: 'Stop level' })
    const input = within(bar).getByRole('spinbutton', { name: 'Stop price' })
    await user.clear(input)
    await user.type(input, '155')
    expect(bar).toHaveTextContent('For a long, the stop must be below the price ($150.00).')
    expect(within(bar).getByRole('button', { name: 'Move stop' })).toBeDisabled()
    await user.clear(input)
    await user.type(input, '149')
    await user.click(within(bar).getByRole('button', { name: 'Move stop' }))
    expect(set).toHaveBeenCalledWith('SOL', { stopLoss: 149 })
    expect(await within(bar).findByRole('alert')).toHaveTextContent('The stop must be below the price.') // and the bar stays, to correct it
  })

  it('puts a dragged stop back where it was when the move is refused, and says why', async () => {
    const refusal = "A trailing stop holds this position's stop at $140.00. Change or remove the trailing stop to loosen it."
    vi.spyOn(api, 'setProtection').mockRejectedValueOnce(new ApiError(400, 'bad_request', refusal)).mockRejectedValue(new ApiError(409, 'rule_blocked', 'Your rule: a stop is never moved away.'))
    const { user } = await open()
    const chip = screen.getByRole('button', { name: /^Stop at \$140\.00/ })
    const drop = async () => {
      fireEvent.pointerDown(chip, at(140))
      fireEvent.pointerMove(chip, at(130))
      fireEvent.pointerUp(chip, at(130))
      fireEvent.click(chip)
      await user.click(screen.getByRole('button', { name: 'Move stop' }))
    }
    await drop()
    const bar = screen.getByRole('group', { name: 'Stop level' })
    expect(await within(bar).findByRole('alert')).toHaveTextContent(refusal)
    expect(bar).toHaveTextContent('Stop $140.00')
    expect(screen.getByRole('slider', { name: 'Stop price' })).toHaveAttribute('aria-valuenow', '140')
    expect(screen.queryByRole('button', { name: 'Move stop' })).not.toBeInTheDocument() // nothing is left to confirm
    await drop()
    expect(await screen.findByText('Your rule: a stop is never moved away.')).toBeInTheDocument()
    expect(screen.getByRole('group', { name: 'Stop level' })).toHaveTextContent('Stop $140.00')
  })

  it('says why a first stop was refused, though there is no line to go back to', async () => {
    vi.spyOn(api, 'setProtection').mockRejectedValue(new ApiError(409, 'rule_blocked', 'Your rule: at most 1% at risk.'))
    const { user } = await open(holding({ stopLoss: null as never }))
    await user.click(tool('Levels 2'))
    await user.click(screen.getByRole('button', { name: 'Set stop' }))
    await user.click(within(screen.getByRole('group', { name: 'Stop level' })).getByRole('button', { name: 'Set stop' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Your rule: at most 1% at risk.')
    expect(screen.queryByRole('group', { name: 'Stop level' })).not.toBeInTheDocument()
  })

  it('asks before it removes a stop', async () => {
    const set = vi.spyOn(api, 'setProtection').mockResolvedValue({ portfolio: { ...holding({ stopLoss: null as never }), revision: 3 } })
    const { user } = await open()
    await user.click(screen.getByRole('button', { name: /^Stop at/ }))
    await user.click(screen.getByRole('button', { name: 'Remove' }))
    expect(set).not.toHaveBeenCalled()
    expect(screen.getByRole('group', { name: 'Stop level' })).toHaveTextContent('Remove the stop at $140.00? Nothing then closes this position')
    await user.click(screen.getByRole('button', { name: 'Remove stop' }))
    expect(set).toHaveBeenCalledExactlyOnceWith('SOL', { stopLoss: null })
    await waitFor(() => expect(screen.queryByRole('button', { name: /^Stop at/ })).not.toBeInTheDocument())
  })

  it('moves an alert in one write', async () => {
    vi.spyOn(api, 'alerts').mockResolvedValue({ alerts: [fx.alert({ op: 'above', price: 160, action: 'notify', notional: null })] })
    const moved = vi.spyOn(client, 'moveAlert').mockResolvedValue({ alert: fx.alert({ op: 'above', price: 170 }) })
    const { user } = await open()
    const chip = await screen.findByRole('button', { name: /^Alert at \$160\.00/ })
    fireEvent.pointerDown(chip, at(160))
    fireEvent.pointerMove(chip, at(170))
    fireEvent.pointerUp(chip, at(170))
    fireEvent.click(chip)
    expect(screen.getByRole('group', { name: 'Alert level' })).toHaveTextContent('Move the alert to $170.00?')
    await user.click(screen.getByRole('button', { name: 'Move alert' }))
    expect(moved).toHaveBeenCalledExactlyOnceWith('al1', 170)
  })

  it('hides a level and says so', async () => {
    const { user } = await open()
    await user.click(tool('Levels 3')) // average, stop, target
    await user.click(screen.getByRole('button', { name: 'Hide stop at $140.00' }))
    expect(screen.queryByRole('button', { name: /^Stop at/ })).not.toBeInTheDocument()
    expect(screen.getByText('2 on the chart, 1 hidden. A hidden stop or alert still works.')).toBeInTheDocument()
    expect(JSON.parse(localStorage.getItem(`chart:${fx.user.id}`)!).hidden).toEqual(['SOL:stop'])
  })
})

describe('tapping a price', () => {
  it('sets an alert there', async () => {
    const create = vi.spyOn(api, 'createAlert').mockResolvedValue({ alert: fx.alert() })
    const { user } = await open()
    tap(100, 182.4)
    await user.click(within(screen.getByRole('group', { name: 'At $182.40' })).getByRole('button', { name: 'Alert me here' }))
    expect(create).toHaveBeenCalledExactlyOnceWith({ symbol: 'SOL', op: 'above', price: 182.4 })
    expect(await screen.findByText('Alert set at $182.40')).toBeInTheDocument()
  })

  it("moves the position's stop only after the same question", async () => {
    const set = vi.spyOn(api, 'setProtection')
    const { user } = await open()
    tap(100, 135)
    await user.click(screen.getByRole('button', { name: 'Move stop here' }))
    expect(screen.getByRole('group', { name: 'Stop level' })).toHaveTextContent('Move stop to $135.00, risk $130?')
    expect(set).not.toHaveBeenCalled()
  })

  it("without a position it fills the ticket's stop and limit, and dragging changes them with no question", async () => {
    const { user } = await open(fx.emptyPortfolio)
    tap(100, 135)
    await user.click(screen.getByRole('button', { name: "Set the ticket's stop here" }))
    expect(document.getElementById('ticket-stop')).toHaveValue(135)
    tap(100, 145)
    await user.click(screen.getByRole('button', { name: 'Buy limit here' }))
    expect(screen.getByLabelText('Trigger price')).toHaveValue(145)

    const chip = screen.getByRole('button', { name: /^Limit buy at \$145\.00/ })
    fireEvent.pointerDown(chip, at(145))
    fireEvent.pointerMove(chip, at(141))
    fireEvent.pointerUp(chip, at(141))
    fireEvent.click(chip)
    expect(screen.getByLabelText('Trigger price')).toHaveValue(141)
    expect(screen.getByRole('group', { name: 'Limit buy level' })).toHaveTextContent('on the ticket, nothing placed yet')
  })

  it('a second tap closes the menu instead of moving it', async () => {
    await open()
    tap(100, 160)
    expect(screen.getByRole('group', { name: 'At $160.00' })).toBeInTheDocument()
    tap(100, 170)
    expect(screen.queryByRole('group', { name: /^At \$/ })).not.toBeInTheDocument()
  })
})

describe('drawings', () => {
  const surface = () => screen.getByTestId('draw-surface')
  /** The nth drawing sent; writes go out one after another. */
  const saved = async (n: number) => {
    await waitFor(() => expect(drawings.save).toHaveBeenCalledTimes(n))
    return drawings.save.mock.calls[n - 1][0]
  }
  const pen = async (user: Awaited<ReturnType<typeof open>>['user'], name: string) => {
    if (!screen.queryByRole('region', { name: 'Draw' })) await user.click(tool('Draw'))
    await user.click(within(screen.getByRole('region', { name: 'Draw' })).getByRole('button', { name }))
  }
  const press = (x: number, y: number) => {
    fireEvent.pointerDown(surface(), at(y, x, 'touch'))
    fireEvent.pointerUp(surface(), at(y, x, 'touch'))
  }

  it('draws a line with one tap, deletes it, and undo puts the same one back', async () => {
    const { user } = await open()
    await pen(user, 'Line')
    press(100, 120)
    const line = await saved(1)
    expect(line).toMatchObject({ symbol: 'SOL', kind: 'hline', currency: 'USD', points: [{ t: T0 + 10 * 3600, price: 120 }] })
    const list = screen.getByRole('list', { name: 'Drawings' })
    expect(list).toHaveTextContent('Line $120.00')
    await user.click(within(list).getByRole('button', { name: 'Delete line at $120.00' }))
    await waitFor(() => expect(drawings.remove).toHaveBeenCalledWith(line.id))
    expect(screen.queryByRole('list', { name: 'Drawings' })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Undo' }))
    expect(await saved(2)).toEqual(line)
  })

  it('draws a trend line by two taps or one drag, each end on its bar and its price', async () => {
    const { user } = await open()
    await pen(user, 'Trend')
    press(20, 120)
    expect(drawings.save).not.toHaveBeenCalled()
    press(80, 130)
    expect((await saved(1)).points).toEqual([{ t: T0 + 2 * 3600, price: 120 }, { t: T0 + 8 * 3600, price: 130 }])

    await pen(user, 'Trend')
    fireEvent.pointerDown(surface(), at(100, 50, 'touch'))
    fireEvent.pointerMove(surface(), at(130, 90, 'touch'))
    fireEvent.pointerUp(surface(), at(180, 120, 'touch'))
    expect((await saved(2)).points).toEqual([{ t: T0 + 5 * 3600, price: 100 }, { t: T0 + 12 * 3600, price: 180 }])
  })

  it('writes a note where it was tapped', async () => {
    const { user } = await open()
    await pen(user, 'Note')
    press(100, 170)
    await user.type(screen.getByRole('textbox', { name: 'Note' }), ' Earnings gap {Enter}')
    expect(await saved(1)).toMatchObject({ kind: 'text', text: 'Earnings gap', points: [{ price: 170 }] })
  })

  it('measures a move and what it means at a leverage, and saves nothing', async () => {
    const { user } = await open()
    await pen(user, 'Measure')
    press(20, 200)
    press(80, 191.6)
    const bar = screen.getByRole('group', { name: 'Measured move' })
    await user.selectOptions(within(bar).getByRole('combobox', { name: 'Leverage' }), '20')
    expect(bar).toHaveTextContent('-4.20% = −84% of margin at 20×')
    expect(bar).toHaveTextContent('6 bars, 6 h')
    await user.selectOptions(within(bar).getByRole('combobox', { name: 'Leverage' }), '50')
    expect(bar).toHaveTextContent('a long at 50× is liquidated before this')
    expect(drawings.save).not.toHaveBeenCalled()
  })

  it('selects one by a tap on it and moves an end of it', async () => {
    const line: Drawing = { id: 'd1', symbol: 'SOL', kind: 'hline', points: [{ t: T0, price: 120 }], currency: 'USD', color: 'blue', text: '' }
    drawings.list.mockResolvedValue({ drawings: [line, { ...line, id: 'd2', currency: 'JPY' }] })
    const { user } = await open()
    await user.click(tool('Draw'))
    expect(await screen.findByText(/^1 more drawn in JPY/)).toBeInTheDocument()
    tap(200, 123)
    expect(screen.getByRole('group', { name: 'Selected drawing' })).toBeInTheDocument()
    const end = screen.getByTestId('anchor')
    fireEvent.pointerDown(end, at(120, 200, 'touch'))
    fireEvent.pointerMove(end, at(110, 200, 'touch'))
    fireEvent.pointerUp(end, at(110, 200, 'touch'))
    await waitFor(() => expect(drawings.save).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ id: 'd1', points: [{ t: T0 + 20 * 3600, price: 110 }] })))
  })

  it('takes a drawing off again when the server refuses it', async () => {
    drawings.save.mockRejectedValue(new ApiError(409, 'conflict', 'This chart has 100 drawings, the most it keeps. Delete one first.'))
    const { user } = await open()
    await pen(user, 'Line')
    press(100, 120)
    expect(await screen.findByText(/^This chart has 100 drawings/)).toBeInTheDocument()
    expect(screen.queryByRole('list', { name: 'Drawings' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Undo' })).toBeDisabled()
  })
})
