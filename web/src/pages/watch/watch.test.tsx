import { screen, waitFor } from '@testing-library/react'
import { beforeEach, expect, test, vi } from 'vitest'
import { ApiError } from '../../lib/api'
import { positionWatch, type WatchedPosition } from '../../lib/positionWatch'
import { renderPage, stubSession } from '../../test/utils'
import { WATCH_DEFAULTS } from '../../../e2e/mock-position-watch'
import { WatchCard, watching } from './WatchCard'
import { WatchChip } from './WatchChip'

const watched = (over: Partial<WatchedPosition> = {}): WatchedPosition => ({
  id: 'w1', account: 'real', accountId: 'a', entryId: '', symbol: 'NVDA', contract: 'NVDAUSDT', marginMode: 'cross', side: 'long', leverage: 20, status: 'watching', awayPct: 30, normalDayPct: 1.5, notes: [],
  snoozedUntil: null, checkedAt: new Date().toISOString(), ...over,
})

beforeEach(() => void stubSession())

test('what is unknown is never shown as fine', () => {
  renderPage(
    <>
      <WatchChip w={undefined} onChange={() => {}} />
      <WatchChip w={watched({ status: 'unseen', awayPct: null, notes: [{ check: 'blind', text: "The watch can't see NVDA long 20×.", about: 'No price.' }] })} onChange={() => {}} />
    </>,
  )
  expect(screen.getByText('Watch: it has not looked at this position yet.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: /Can't tell how close it is for real NVDA long 20×/ })).toBeInTheDocument()
  expect(screen.queryByText('Nothing to say')).toBeNull()
})

test('a position is snoozed and woken', async () => {
  const until = new Date(Date.now() + 8 * 3_600_000).toISOString()
  const snooze = vi.spyOn(positionWatch, 'snooze').mockResolvedValue(watched({ snoozedUntil: until }))
  const onChange = vi.fn()
  const { user } = renderPage(<WatchChip w={watched()} onChange={onChange} />)
  await user.click(screen.getByRole('button', { name: /^Watch: Nothing to say/ }))
  expect(screen.getByText(/30\.0% from its liquidation\. None of your checks/)).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: '8 hours' }))
  expect(snooze).toHaveBeenCalledWith('w1', 8)
  expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ snoozedUntil: until }))
})

test('the settings are saved as typed, and a wrong number is not', async () => {
  vi.spyOn(positionWatch, 'get').mockResolvedValue({ settings: WATCH_DEFAULTS, defaults: WATCH_DEFAULTS, positions: [watched()] })
  const save = vi.spyOn(positionWatch, 'save').mockImplementation(async (s) => s)
  const { user } = renderPage(<WatchCard />)
  const first = await screen.findByRole('spinbutton', { name: 'First warning, percent away' })
  expect(screen.queryByRole('button', { name: 'Save' })).toBeNull() // nothing changed yet
  await user.clear(first)
  expect(screen.getByText('From 0.2 to 50.')).toBeInTheDocument()
  const button = screen.getByRole('button', { name: 'Save' })
  expect(button).toBeDisabled()
  await user.type(first, '7.5')
  await user.click(screen.getByRole('checkbox', { name: 'Leverage without a stop' }))
  expect(screen.queryByRole('spinbutton', { name: 'Minutes without a stop' })).toBeNull()
  await user.click(button)
  await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Saved.'))
  expect(save.mock.calls[0][0]).toMatchObject({ liquidation: { on: true, steps: [{ pct: 7.5, days: 3 }, { pct: 3, days: 1.5 }, { pct: 1, days: 0.5 }] }, noStop: { on: false, minutes: 10 } })
  await user.click(screen.getByRole('button', { name: 'Use the defaults' }))
  expect(first).toHaveValue(5)
})

test('an API without the watch shows no card', async () => {
  const get = vi.spyOn(positionWatch, 'get').mockRejectedValue(new ApiError(404, 'not_found', 'Not found'))
  renderPage(<WatchCard />)
  await waitFor(() => expect(get).toHaveBeenCalled())
  await waitFor(() => expect(screen.queryByText('Position watch')).toBeNull())
})

test('how many are watched, by whose money', () => {
  expect(watching([])).toBe('Nothing is open, so there is nothing to watch.')
  expect(watching([watched()])).toBe('Watching 1 real position.')
  expect(watching([watched({ status: 'unseen' })])).toBe("Watching 1 real position. It can't tell how close it is to liquidation.")
  expect(watching([watched(), watched({ status: 'unseen', snoozedUntil: 'x' }), watched({ account: 'paper' })])).toBe(
    "Watching 3 positions, 2 real and 1 paper. It can't tell how close 1 of them is to liquidation. Quiet about 1 for now.",
  )
})
