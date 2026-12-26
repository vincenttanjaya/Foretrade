import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as lib from '../../lib/check'
import { strategyCheck } from '../../test/check'
import { strategy } from '../../test/fixtures'
import { CheckCard, CheckDetails } from './check'

const { spec } = strategy()
const spy = () => vi.spyOn(lib, 'checkRun')
let asked: ReturnType<typeof spy>

beforeEach(() => {
  asked = spy()
})

describe('CheckCard', () => {
  it('says it in words first, marks what to be careful with, and shows both parts and the grid', async () => {
    asked.mockResolvedValue(strategyCheck())
    render(<CheckCard spec={spec} endT={1_790_000_000} />)
    expect(screen.getByRole('status', { name: 'Checking the backtest' })).toBeInTheDocument()
    expect(await screen.findByText('This result could be luck.')).toBeInTheDocument()
    expect(asked).toHaveBeenCalledWith(spec, 1_790_000_000, null, expect.any(AbortSignal))

    const careful = screen.getAllByText('Careful').map((b) => b.closest('h3')?.textContent)
    expect(careful).toEqual(['Random datesCareful', 'Earlier and laterCareful'])
    expect(screen.getByText('-19.6% to +41.7%')).toBeInTheDocument()

    const parts = screen.getByRole('table', { name: /earlier and the later part/ })
    expect(within(parts).getByRole('row', { name: /^These rules/ })).toHaveTextContent('+27.9%-2.7%')
    const grid = screen.getByRole('table', { name: 'The return with nearby settings' })
    expect(within(grid).getAllByRole('row')).toHaveLength(6)
    expect(within(grid).getByText('+25%')).toHaveClass('outline-accent') // the rules themselves
    expect(within(grid).getByText('n/a')).toHaveAttribute('title', 'These settings cannot be run')
  })

  it('shows only what could be checked', async () => {
    asked.mockResolvedValue(strategyCheck({ verdict: 'few', headline: 'Too few trades to tell: only 4.', parts: null, best: null, nearby: null }))
    render(<CheckCard spec={spec} endT={1} />)
    expect(await screen.findByText('Too few trades to tell: only 4.')).toBeInTheDocument()
    expect(screen.queryByRole('table')).toBeNull()
    expect(screen.queryByText('Nearby settings')).toBeNull()
  })

  it('has one row of settings when the rules have one number, and asks again for a changed run', async () => {
    const one = strategyCheck()
    asked.mockResolvedValue(strategyCheck({ nearby: { ...one.nearby!, rows: null, cells: [one.nearby!.cells[2]] } }))
    const { rerender } = render(<CheckCard spec={spec} endT={1} />)
    const grid = await screen.findByRole('table', { name: 'The return with nearby settings' })
    expect(within(grid).getAllByRole('row')).toHaveLength(2)
    rerender(<CheckCard spec={{ ...spec, stopLossPct: 2 }} endT={1} />)
    await waitFor(() => expect(asked).toHaveBeenCalledTimes(2))
  })

  it('names a failure and tries again', async () => {
    asked.mockRejectedValueOnce(new Error('x')).mockResolvedValue(strategyCheck())
    render(<CheckCard spec={spec} endT={1} />)
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('This result could be luck.')).toBeInTheDocument()
  })
})

it('a leveraged run is checked under its own rules, once it is opened', async () => {
  asked.mockResolvedValue(strategyCheck({ leverage: 10 }))
  render(<CheckDetails spec={spec} endT={7} perp={{ leverage: 10 }} />)
  expect(asked).not.toHaveBeenCalled()
  await userEvent.click(screen.getByText('Could this be luck?'))
  expect(await screen.findByText('This result could be luck.')).toBeInTheDocument()
  expect(asked).toHaveBeenCalledWith(spec, 7, { leverage: 10 }, expect.any(AbortSignal))
})
