import { act, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'
import { api, ApiError } from '../../lib/api'
import * as fx from '../../test/fixtures'
import { renderPage, stubSession } from '../../test/utils'
import { AccountPage } from './AccountPage'

const T0 = Date.now() - 3600_000
/** Trades n…m, newest first; a higher number is newer. Small pages: the server sets their size, and hundreds of rows are slow to draw here. */
const trades = (from: number, to: number) =>
  Array.from({ length: from - to + 1 }, (_, i) => fx.trade({ id: `t${from - i}`, note: `Fill #${from - i}`, createdAt: new Date(T0 + (from - i) * 1000).toISOString() }))
const card = () => screen.getByRole('heading', { name: 'Every simulated fill' }).closest('.card') as HTMLElement
const shown = () => within(card()).queryAllByText(/^Fill #/).map((el) => Number(el.textContent!.slice(6)))
const range = (from: number, to: number) => Array.from({ length: from - to + 1 }, (_, i) => from - i)

let session: ReturnType<typeof stubSession>
const open = () => renderPage(<AccountPage />, { route: '/account', path: '/account' })
const revise = (revision: number) => {
  session.portfolio.mockResolvedValue({ portfolio: { ...fx.portfolio, revision } })
  document.dispatchEvent(new Event('visibilitychange'))
}

beforeEach(() => {
  session = stubSession({ portfolio: { ...fx.portfolio, revision: 1 } })
  vi.spyOn(api, 'copyPlans').mockResolvedValue({ plans: [] })
  vi.spyOn(api, 'portfolioEquity').mockResolvedValue(fx.equityCurve())
  vi.spyOn(api, 'portfolioAttribution').mockResolvedValue(fx.attribution)
  vi.spyOn(api, 'portfolioReview').mockResolvedValue(fx.review())
})

it('loads older trades on request, retries a failure, and says when the history ends', async () => {
  const read = vi.spyOn(api, 'trades')
    .mockResolvedValueOnce({ trades: trades(106, 87), nextCursor: 'c87' })
    .mockRejectedValueOnce(new ApiError(502, 'upstream', 'Try that again.'))
    .mockResolvedValueOnce({ trades: trades(86, 7), nextCursor: 'c7' })
    .mockResolvedValueOnce({ trades: trades(6, 1), nextCursor: null })
  const { user } = open()
  const more = await within(card()).findByRole('button', { name: 'Load more' })
  expect(card()).toHaveTextContent('20 newest trades')
  await waitFor(() => expect(api.portfolioEquity).toHaveBeenCalled()) // the chart's own first read
  const curves = vi.mocked(api.portfolioEquity).mock.calls.length

  await user.click(more)
  expect(await within(card()).findByRole('alert')).toHaveTextContent('Try that again.')
  expect(shown()).toEqual(range(106, 87)) // the loaded rows stay
  await user.click(within(card()).getByRole('button', { name: 'Try again' }))
  await waitFor(() => expect(shown()).toEqual(range(106, 7)))
  expect(read).toHaveBeenLastCalledWith(100, expect.any(AbortSignal), 'c87')
  expect(within(card()).queryByRole('alert')).toBeNull()

  await user.click(within(card()).getByRole('button', { name: 'Load more' }))
  await waitFor(() => expect(shown()).toEqual(range(106, 1)))
  expect(within(card()).queryByRole('button', { name: 'Load more' })).toBeNull()
  expect(card()).toHaveTextContent('All 106 trades')
  expect(api.portfolioEquity).toHaveBeenCalledTimes(curves) // older rows do not switch the chart's range
})

it('keeps the loaded pages, without a duplicate, when a new fill refreshes the history', async () => {
  const read = vi.spyOn(api, 'trades')
    .mockResolvedValueOnce({ trades: trades(40, 21), nextCursor: 'c21' })
    .mockResolvedValueOnce({ trades: trades(20, 1), nextCursor: null })
    .mockResolvedValueOnce({ trades: trades(41, 22), nextCursor: 'c22' })
  const { user } = open()
  await user.click(await within(card()).findByRole('button', { name: 'Load more' }))
  await waitFor(() => expect(shown()).toHaveLength(40))
  revise(2)
  await waitFor(() => expect(shown()).toEqual(range(41, 1)))
  expect(read).toHaveBeenCalledTimes(3)

  read.mockResolvedValue({ trades: [], nextCursor: null }) // reset elsewhere: nothing old may linger
  revise(3)
  expect(await within(card()).findByText('No trades yet')).toBeInTheDocument()
})

it('drops an older page that answers after a reset', async () => {
  let answer!: (r: Awaited<ReturnType<typeof api.trades>>) => void
  vi.spyOn(api, 'trades')
    .mockResolvedValueOnce({ trades: trades(40, 21), nextCursor: 'c21' })
    .mockReturnValueOnce(new Promise((resolve) => { answer = resolve }))
    .mockResolvedValue({ trades: [fx.trade({ id: 'after', note: 'Fill #999' })], nextCursor: null })
  const { user } = open()
  await user.click(await within(card()).findByRole('button', { name: 'Load more' }))
  expect(within(card()).getByRole('button', { name: 'Load more' })).toBeDisabled()
  revise(2)
  await waitFor(() => expect(shown()).toEqual([999]))
  await act(async () => answer({ trades: trades(20, 1), nextCursor: null }))
  expect(shown()).toEqual([999])
})

it('exports the history as a dated CSV file, and toasts a failure', async () => {
  vi.spyOn(api, 'trades').mockResolvedValue({ trades: trades(2, 1), nextCursor: null })
  const file = new Blob(['createdAt\r\n'], { type: 'text/csv' })
  const read = vi.spyOn(api, 'tradesCsv').mockResolvedValue(file)
  const create = vi.fn(() => 'blob:csv')
  Object.defineProperties(URL, { createObjectURL: { value: create, configurable: true }, revokeObjectURL: { value: vi.fn(), configurable: true } })
  const saved: string[] = []
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) { saved.push(this.download) })
  const { user } = open()
  const button = within(card()).getByRole('button', { name: 'Export CSV' })
  expect(button).toBeDisabled() // until the trades are in
  await waitFor(() => expect(button).toBeEnabled())
  await user.click(button)
  await waitFor(() => expect(saved).toEqual([`foretrade-trades-${new Date().toISOString().slice(0, 10)}.csv`]))
  expect(create).toHaveBeenCalledWith(file)

  read.mockRejectedValueOnce(new TypeError('network error')) // a stream cut short: the body, not the request, fails
  await user.click(button)
  expect(await screen.findByText('The export was interrupted. Please try again.')).toBeInTheDocument()
  expect(saved).toHaveLength(1)
  expect(button).toBeEnabled()
})

it('has nothing to export or page without trades', async () => {
  vi.spyOn(api, 'trades').mockResolvedValue({ trades: [] })
  open()
  await within(card()).findByText('No trades yet')
  expect(within(card()).getByRole('button', { name: 'Export CSV' })).toBeDisabled()
  expect(within(card()).queryByRole('button', { name: 'Load more' })).toBeNull()
})
