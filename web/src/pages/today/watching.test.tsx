import { act, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../../lib/api'
import { fromHigh, moved, watch, type Watchlist } from '../../lib/watch'
import { watchItem, watchlists, watchRows } from '../../test/watch'
import { renderPage } from '../../test/utils'
import { WatchCard } from './WatchCard'
import { WatchProvider, WatchStar } from './watching'

let lists: Watchlist[]
beforeEach(() => {
  lists = watchlists()
  vi.spyOn(watch, 'lists').mockImplementation(async () => lists)
  vi.spyOn(watch, 'rows').mockImplementation(async (id) => ({ rows: lists.find((l) => l.id === id)!.items.map((i) => watchRows[i.symbol]), more: false }))
})
const star = (symbol: string) => renderPage(<WatchProvider><WatchStar symbol={symbol} /></WatchProvider>)
const card = () => renderPage(<WatchProvider><WatchCard /></WatchProvider>)
const card$ = () => screen.findByRole('region', { name: 'Watching' })

describe('WatchStar', () => {
  it('starts the first list with one tap', async () => {
    lists = []
    const put = vi.spyOn(watch, 'put').mockResolvedValue({ id: 'w1', name: 'Watchlist', items: [watchItem('NVDA')] })
    const { user } = star('NVDA')
    await user.click(await screen.findByRole('button', { name: 'Watch NVDA' }))
    expect(put).toHaveBeenCalledExactlyOnceWith('default', 'NVDA')
    expect(await screen.findByRole('button', { name: 'Watching NVDA. Change or stop' })).toBeEnabled()
    expect(screen.getByText('NVDA is on your watchlist, on the Today page.')).toBeInTheDocument()
  })

  it('says why it could not, and can be tapped again', async () => {
    lists = []
    vi.spyOn(watch, 'put').mockRejectedValue(new ApiError(409, 'conflict', 'A list holds 40 markets. Take one off first.'))
    const { user } = star('NVDA')
    await user.click(await screen.findByRole('button', { name: 'Watch NVDA' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('A list holds 40 markets.')
    expect(screen.getByRole('button', { name: 'Watch NVDA' })).toBeEnabled()
  })

  it('is not there while it cannot tell whether the market is watched', async () => {
    const read = vi.mocked(watch.lists).mockRejectedValue(new ApiError(500, 'internal', ''))
    star('NVDA')
    await waitFor(() => expect(read).toHaveBeenCalled())
    await act(async () => {})
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('never loses a note by a tap: it opens what is kept, and saves it on the lists ticked', async () => {
    const put = vi.spyOn(watch, 'put').mockImplementation(async (id) => ({ ...lists.find((l) => l.id === id)!, items: [watchItem('NVDA')] }))
    const { user } = star('NVDA')
    await user.click(await screen.findByRole('button', { name: 'Watching NVDA. Change or stop' }))
    const dialog = screen.getByRole('dialog', { name: 'Watching NVDA' })
    expect(put).not.toHaveBeenCalled()
    const target = within(dialog).getByRole('textbox', { name: 'Target price (USD), optional' })
    expect(target).toHaveValue('150')
    expect(target).not.toHaveFocus() // no keyboard over the dialog on a phone
    expect(within(dialog).getByRole('checkbox', { name: 'Watchlist' })).toBeChecked()
    await user.click(within(dialog).getByRole('checkbox', { name: 'Asia chips' }))
    await user.clear(target)
    await user.type(target, '-3')
    expect(within(dialog).getByText('Enter a price above 0.')).toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: 'Save' })).toBeDisabled()
    await user.clear(target)
    await user.type(target, '1,150.5')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    const change = { note: 'Wait for the earnings call', target: 1150.5 }
    await waitFor(() => expect(put.mock.calls).toEqual([['w1', 'NVDA', change], ['w2', 'NVDA', change]]))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  it('stops watching on every list, and keeps the dialog when that fails', async () => {
    lists[1].items.push(watchItem('NVDA'))
    const remove = vi.spyOn(watch, 'remove').mockRejectedValueOnce(new ApiError(500, 'internal', 'Something went wrong.'))
    const { user } = star('NVDA')
    await user.click(await screen.findByRole('button', { name: 'Watching NVDA. Change or stop' }))
    await user.click(screen.getByRole('button', { name: 'Stop watching' }))
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    remove.mockImplementation(async (id) => ({ ...lists.find((l) => l.id === id)!, items: [] }))
    await user.click(screen.getByRole('button', { name: 'Stop watching' }))
    expect(await screen.findByRole('button', { name: 'Watch NVDA' })).toBeInTheDocument()
    expect(remove.mock.calls.slice(1)).toEqual([['w1', 'NVDA'], ['w2', 'NVDA']])
  })
})

describe('WatchCard', () => {
  it('says what each market did, in its own currency', async () => {
    const { user } = card()
    const region = await card$()
    await within(region).findByText('JPY 4,850.00')
    const rows = within(region).getAllByRole('listitem').map((r) => r.textContent)
    expect(rows[0]).toContain('$174.80')
    expect(rows[0]).toContain('7 days −3.1% · 18% below its 52-week high')
    expect(rows[0]).toContain('Target $150.00, 14% below the price')
    expect(rows[0]).toContain('Wait for the earnings call')
    expect(rows[1]).toContain('delayed')
    expect(rows[2]).toContain('at its 52-week high')
    expect(within(region).getByRole('link', { name: '6501.T' })).toHaveAttribute('href', '/trade/6501.T')
    await user.click(within(region).getByRole('button', { name: 'Asia chips' }))
    expect(await within(region).findByText('9.2% below its high since Jun 1')).toBeInTheDocument()
  })

  it('is not there before anything is watched', async () => {
    lists = []
    card()
    await waitFor(() => expect(watch.lists).toHaveBeenCalled())
    await act(async () => {})
    expect(screen.queryByRole('region')).toBeNull()
  })

  it('keeps the list when the prices do not load, and invents none', async () => {
    vi.mocked(watch.rows).mockRejectedValue(new ApiError(502, 'upstream', ''))
    card()
    const region = await card$()
    expect(await within(region).findByText("The prices didn't load. Trying again by itself.")).toBeInTheDocument()
    expect(within(region).getAllByText('No price')).toHaveLength(3)
    expect(within(region).queryByText(/52-week high/)).toBeNull()
  })

  it('orders by hand, and reads the list again when it changed elsewhere', async () => {
    const edit = vi.spyOn(watch, 'edit').mockImplementation(async (id, { order }) => ({ ...lists.find((l) => l.id === id)!, items: order!.map(watchItem) }))
    const { user } = card()
    const region = await card$()
    await user.click(within(region).getByRole('button', { name: 'Arrange' }))
    expect(within(region).getByRole('button', { name: 'Move NVDA up' })).toBeDisabled()
    expect(within(region).getByRole('button', { name: 'Move BTC down' })).toBeDisabled()
    await user.click(within(region).getByRole('button', { name: 'Move BTC up' }))
    expect(edit).toHaveBeenCalledExactlyOnceWith('w1', { order: ['NVDA', 'BTC', '6501.T'] })
    await waitFor(() => expect(within(region).getByRole('button', { name: 'Move 6501.T down' })).toBeDisabled())

    edit.mockRejectedValueOnce(new ApiError(409, 'conflict', 'This list changed elsewhere. Look at it again, then put it in order.'))
    lists[0] = { ...lists[0], items: ['BTC', 'NVDA'].map(watchItem) }
    await user.click(within(region).getByRole('button', { name: 'Move BTC up' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('This list changed elsewhere.')
    await waitFor(() => expect(within(region).queryByText('Hitachi')).toBeNull())
  })

  it('makes, renames and deletes lists, and asks before it deletes', async () => {
    const create = vi.spyOn(watch, 'create').mockResolvedValue({ id: 'w3', name: 'Cheap', items: [] })
    const drop = vi.spyOn(watch, 'drop').mockResolvedValue(undefined)
    const { user } = card()
    const region = await card$()
    await user.click(within(region).getByRole('button', { name: 'Arrange' }))
    await user.click(within(region).getByRole('button', { name: 'New list' }))
    await user.type(within(region).getByRole('textbox', { name: 'Name of the new list' }), 'Cheap')
    await user.click(within(region).getByRole('button', { name: 'Save' }))
    expect(create).toHaveBeenCalledWith('Cheap')
    expect(await within(region).findByRole('button', { name: 'Cheap', pressed: true })).toBeInTheDocument()

    await user.click(within(region).getByRole('button', { name: 'Watchlist' }))
    await user.click(within(region).getByRole('button', { name: 'Delete list' }))
    expect(within(region).getByText('Delete “Watchlist” and its 3 markets?')).toBeInTheDocument()
    expect(drop).not.toHaveBeenCalled()
    await user.click(within(region).getByRole('button', { name: 'Delete' }))
    expect(drop).toHaveBeenCalledExactlyOnceWith('w1')
    await waitFor(() => expect(within(region).queryByRole('button', { name: 'Watchlist' })).toBeNull())
  })
})

it('puts moves and distances in words', () => {
  expect([moved(['a', 'b', 'c'], 'c', -1), moved(['a', 'b'], 'a', -1), moved(['a', 'b'], 'x', 1)]).toEqual([['a', 'c', 'b'], ['a', 'b'], ['a', 'b']])
  expect([fromHigh(-41.2, null), fromHigh(-0.01, null), fromHigh(-3.04, '2026-06-01')]).toEqual(['41% below its 52-week high', 'at its 52-week high', '3.0% below its high since Jun 1'])
})
