import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { api, ApiError } from '../../lib/api'
import { PortfolioProvider } from '../../lib/portfolio'
import * as fx from '../../test/fixtures'
import { PortfolioNotice } from './PortfolioNotice'

const down = new ApiError(502, 'upstream', 'Market data is unavailable right now. Try again shortly.')
const show = () => render(<PortfolioProvider><PortfolioNotice /></PortfolioProvider>)
const poll = () => act(() => vi.advanceTimersByTimeAsync(30_000))

beforeEach(() => { vi.useFakeTimers({ shouldAdvanceTime: true, now: new Date('2027-01-04T15:00:00Z') }) })
afterEach(() => { vi.useRealTimers() })

it('says why there is no account to see, until it is read', async () => {
  const read = vi.spyOn(api, 'portfolio').mockRejectedValue(down)
  show()
  expect(await screen.findByRole('status')).toHaveTextContent(/can't be read right now.*Nothing in it is lost.*Trying again/)
  read.mockResolvedValue({ portfolio: fx.portfolio })
  await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(screen.getByRole('button', { name: 'Try now' }))
  expect(screen.queryByRole('status')).toBeNull()
})

it('says how old the numbers are after two missed reads, not one', async () => {
  const read = vi.spyOn(api, 'portfolio').mockResolvedValue({ portfolio: fx.portfolio })
  show()
  await act(() => vi.advanceTimersByTimeAsync(0))
  const at = new Date().toLocaleTimeString('en-US', { hour: 'numeric', minute: '2-digit' })
  read.mockRejectedValue(down)
  await poll()
  expect(screen.queryByRole('status')).toBeNull()
  await poll()
  expect(screen.getByRole('status')).toHaveTextContent(`These numbers are from ${at}, and stops may not be watched.`)
  read.mockResolvedValue({ portfolio: fx.portfolio })
  await poll()
  expect(screen.queryByRole('status')).toBeNull()
})
