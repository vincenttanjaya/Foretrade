import { act, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../../lib/api'
import { listed, today, when, type TodayKey, type TodaySection } from '../../lib/today'
import { quietSections, todaySections } from '../../test/today'
import { currentPath, renderPage, stubSession } from '../../test/utils'
import { askPrompt, TodayPage } from './TodayPage'

const answer = (all: Record<TodayKey, TodaySection>) => vi.spyOn(today, 'section').mockImplementation(async (key) => all[key])
const show = () => renderPage(<TodayPage />, { route: '/today', path: '/today', routes: { '/live': <p>live</p>, '/': <p>agent</p> } })

beforeEach(() => void stubSession())

describe('TodayPage', () => {
  it('puts danger first, says whose money it is, and leads to one action', async () => {
    answer(todaySections())
    const { user } = show()
    const now = await screen.findByRole('region', { name: 'Now' })
    const rows = within(now).getAllByRole('listitem')
    expect(rows).toHaveLength(6)
    expect(rows[0]).toHaveTextContent('Danger: SMSN long 20×: a 4.5% fall liquidates it.')
    expect(within(rows[0]).getByText('Real')).toBeInTheDocument()
    expect(within(rows[3]).getByText('Paper')).toBeInTheDocument()
    expect(rows[3]).toHaveTextContent(/until /)
    expect(within(rows[2]).getByText('Real')).toBeInTheDocument()
    expect(within(rows[4]).queryByText(/^(Real|Paper)$/)).toBeNull()
    expect(rows[4]).toHaveTextContent('2h ago')
    expect(now).not.toHaveTextContent('Nothing needs you')
    expect(screen.getAllByRole('region').map((r) => r.querySelector('h2')!.textContent)).toEqual(['Now', 'Last 24 hours', 'Coming up', 'Ideas'])
    expect(screen.getByRole('region', { name: 'Last 24 hours' })).toHaveTextContent('2 more, less pressing')
    await user.click(within(rows[0]).getByRole('link', { name: 'Open My trades: SMSN long 20×: a 4.5% fall liquidates it.' }))
    expect(currentPath()).toBe('/live')
  })

  it('says a quiet day in one line, and what it did not look at', async () => {
    answer(quietSections())
    show()
    expect(await screen.findByText('Nothing needs you right now.')).toBeInTheDocument()
    expect(screen.getByText('Checked 2 paper positions and your alerts of the last day.')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Add real trades' })).toHaveAttribute('href', '/live')
    expect(screen.queryByRole('button', { name: 'Talk it through' })).toBeNull()
    // The hours are still coming; the cards with nothing to say are gone.
    await waitFor(() => expect(screen.getAllByRole('region').map((r) => r.querySelector('h2')!.textContent)).toEqual(['Now', 'Coming up']))
  })

  it('never calls a day quiet when a source could not be read', async () => {
    const all = quietSections()
    all.now = { ...all.now, skipped: ['your real positions', 'your rules'] }
    all.happened = { ...all.happened, skipped: ['your notifications'] }
    answer(all)
    show()
    expect(await screen.findByText(/Could not read your real positions and your rules just now, so this is not complete/)).toBeInTheDocument()
    expect(screen.queryByText('Nothing needs you right now.')).toBeNull()
    expect(screen.getByRole('region', { name: 'Last 24 hours' })).toHaveTextContent('Could not read your notifications')
  })

  it('keeps the other cards when one fails, and tries again', async () => {
    const all = todaySections()
    const read = vi.spyOn(today, 'section').mockImplementation(async (key) => {
      if (key === 'now') throw new ApiError(500, 'internal', 'Something went wrong.')
      return all[key]
    })
    const { user } = show()
    const now = await screen.findByRole('region', { name: 'Now' })
    expect(within(now).getByRole('alert')).toHaveTextContent("This part didn't load.")
    expect(await screen.findByRole('region', { name: 'Coming up' })).toBeInTheDocument()
    read.mockImplementation(async (key) => all[key])
    await user.click(within(now).getByRole('button', { name: 'Try again' }))
    expect(await within(now).findByText(/SMSN long 20×/)).toBeInTheDocument()
  })

  it('keeps what it read when a later read fails, and says how old it is', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const all = todaySections()
      const read = answer(all)
      show()
      await screen.findByText(/SMSN long 20×/)
      read.mockRejectedValue(new ApiError(0, 'network', 'offline'))
      await act(() => vi.advanceTimersByTimeAsync(121_000))
      expect(screen.getByText(/SMSN long 20×/)).toBeInTheDocument()
      expect(within(screen.getByRole('region', { name: 'Now' })).getByText(/Couldn't refresh. This is from 2m ago/)).toBeInTheDocument()
    } finally {
      vi.useRealTimers()
    }
  })

  it('shows the exchanges on the user’s own clock', async () => {
    answer(todaySections())
    show()
    const markets = await screen.findByRole('list', { name: 'Stock exchanges' })
    const rows = within(markets).getAllByRole('listitem').map((r) => r.textContent)
    expect(rows[0]).toMatch(/^New YorkNo trading today, opens /)
    expect(rows[1]).toMatch(/^TokyoOpen, closes /)
    expect(rows[4]).toMatch(/^TaipeiClosed, opens /)
  })
})

describe('askPrompt', () => {
  it('repeats the measured lines, without the words of a script alert', () => {
    const prompt = askPrompt(todaySections().now.items)
    expect(prompt).toContain('- Real: SMSN long 20×: a 4.5% fall liquidates it. Liquidation at $59.70. No stop is set.')
    expect(prompt).toContain("- Paper: $220.00 left before today's loss limit.")
    expect(prompt).not.toContain('SuperTrend')
    expect(prompt.length).toBeLessThan(4000) // what the chat takes
    expect(askPrompt(Array.from({ length: 8 }, () => ({ ...todaySections().now.items[0], detail: 'x'.repeat(900) }))).length).toBeLessThan(4000)
  })
})

describe('words', () => {
  it('lists names', () => {
    expect([[], ['a'], ['a', 'b'], ['a', 'b', 'c']].map(listed)).toEqual(['', 'a', 'a and b', 'a, b and c'])
  })
  it('says when something comes', () => {
    const now = new Date(2026, 11, 25, 22, 0)
    const at = (d: number, h: number, m = 0) => when(new Date(2026, 11, d, h, m).toISOString(), now)
    expect([at(25, 23, 30), at(26, 0, 5), at(28, 9, 30), at(31, 21), when(new Date(2027, 0, 4, 9).toISOString(), now)]).toEqual(['11:30 PM', 'tomorrow 12:05 AM', 'Mon 9:30 AM', 'Thu 9:00 PM', 'Jan 4'])
  })
})
