import { act, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError } from '../../lib/api'
import * as fx from '../../test/fixtures'
import { renderPage, stubSession } from '../../test/utils'
import type { ForecastSummary } from '../../lib/types'
import { ForecastsPage } from './ForecastsPage'

const f = (n: number, over: Partial<ForecastSummary> = {}) =>
  fx.forecastSummary({ id: `f${n}`, question: `Question ${n}?`, createdAt: new Date(1_790_000_000_000 + n * 60_000).toISOString(), ...over })
const run = (from: number, to: number, over: Partial<ForecastSummary> = {}) => Array.from({ length: from - to + 1 }, (_, i) => f(from - i, over))
const open = () => renderPage(<ForecastsPage />, { route: '/forecasts', path: '/forecasts' })
const rows = () => screen.queryAllByText(/^Question \d+\?$/).map((el) => Number(/\d+/.exec(el.textContent!)![0]))
const numbers = (from: number, to: number) => run(from, to).map((x) => Number(x.id.slice(1)))

beforeEach(() => {
  stubSession()
  vi.spyOn(api, 'trackRecord').mockResolvedValue(fx.trackRecord())
})

describe('ForecastsPage · older forecasts', () => {
  it('counts the loaded forecasts as a minimum, pages to the end, and retries a failure', async () => {
    const older = vi.fn<typeof api.forecasts>()
      .mockRejectedValueOnce(new ApiError(500, 'internal', 'Something went wrong.'))
      .mockResolvedValueOnce({ forecasts: run(3, 1), nextCursor: null })
    vi.spyOn(api, 'forecasts').mockImplementation(async (filter = {}, signal) =>
      filter.before ? older(filter, signal) : { forecasts: run(203, 4), nextCursor: 'c4' })
    const { user } = open()
    expect(await screen.findByText('Foretrade · 200+ forecasts')).toBeInTheDocument()
    expect(screen.getByText('0 in flight · 200+ completed')).toBeInTheDocument()
    expect(screen.getByText('Showing 200 of 200 loaded forecasts')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^All/ })).toHaveTextContent('200+')

    await user.click(screen.getByRole('button', { name: 'Load more' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Something went wrong.')
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('Foretrade · 203 forecasts')).toBeInTheDocument()
    expect(older).toHaveBeenLastCalledWith({ before: 'c4' }, expect.any(AbortSignal))
    expect(rows()).toEqual(numbers(203, 1))
    expect(screen.getByText('All 203 forecasts')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull()
  })

  it('reaches a match on an older page: the button stays under an empty search', async () => {
    vi.spyOn(api, 'forecasts').mockImplementation(async (filter = {}) =>
      filter.before ? { forecasts: run(3, 1), nextCursor: null } : { forecasts: run(5, 4), nextCursor: 'c4' })
    const { user } = open()
    await user.type(await screen.findByRole('searchbox'), 'Question 2')
    expect(screen.getByText('No forecasts match these filters.')).toBeInTheDocument()
    expect(screen.getByText('Search, filters and sorting cover the 2 forecasts loaded so far.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Load more' }))
    await waitFor(() => expect(rows()).toEqual([2]))
  })

  it('keeps loaded pages through the poll, and drops an older run its update replaced', async () => {
    let first = { forecasts: [f(9, { status: 'running', parentId: 'f2', headline: null, completedAt: null }), ...run(8, 6)], nextCursor: 'c6' }
    const read = vi.spyOn(api, 'forecasts').mockImplementation(async (filter = {}) =>
      filter.before ? { forecasts: run(5, 1), nextCursor: null } : first)
    const { user } = open()
    await user.click(await screen.findByRole('button', { name: 'Load more' }))
    await waitFor(() => expect(rows()).toEqual(numbers(9, 1)))
    const polls = read.mock.calls.length
    first = { forecasts: [f(9, { parentId: 'f2' }), ...run(8, 6)], nextCursor: 'c6' }
    await act(async () => { document.dispatchEvent(new Event('visibilitychange')) })
    expect(read.mock.calls.length).toBeGreaterThan(polls)
    await waitFor(() => expect(rows()).toEqual([9, 8, 7, 6, 5, 4, 3, 1])) // f2 reads as f9 now
  })

  it('pages the archive on its own', async () => {
    const read = vi.spyOn(api, 'forecasts').mockImplementation(async (filter = {}) =>
      filter.status !== 'archived' ? { forecasts: run(9, 8), nextCursor: null }
        : filter.before ? { forecasts: run(5, 4, { status: 'archived' }), nextCursor: null }
          : { forecasts: run(7, 6, { status: 'archived' }), nextCursor: 'a6' })
    const { user } = open()
    await user.click(await screen.findByRole('button', { name: /^Archived/ }))
    await user.click(await screen.findByRole('button', { name: 'Load more' }))
    await waitFor(() => expect(rows()).toEqual([7, 6, 5, 4]))
    expect(read).toHaveBeenLastCalledWith({ status: 'archived', before: 'a6' }, expect.any(AbortSignal))
    await user.click(screen.getByRole('button', { name: /^All/ }))
    expect(rows()).toEqual([9, 8])
    expect(within(document.body).queryByRole('button', { name: 'Load more' })).toBeNull()
  })
})
