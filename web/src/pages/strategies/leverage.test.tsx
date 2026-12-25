import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { leveraged } from '../../../e2e/mock-leverage'
import { ApiError } from '../../lib/api'
import * as perp from '../../lib/perpBacktest'
import type { StrategySpec } from '../../lib/types'
import * as fx from '../../test/fixtures'
import { renderPage, stubSession } from '../../test/utils'
import { LeverageCard } from './leverage'

const { spec, metrics, equity, benchmark, trades } = fx.strategy()
const answer = (s: StrategySpec, o: perp.PerpOptions) => leveraged(s, o, { metrics, equity, benchmark, trades }, (m) => new Error(m))
const row = (at: string) => screen.getByRole('rowheader', { name: at }).closest('tr')!

beforeEach(() => stubSession())

describe('LeverageCard', () => {
  it('says what the leverage did, beside 1x and buying and holding', async () => {
    const ask = vi.spyOn(perp, 'perpBacktest').mockImplementation(async (s, o) => answer(s, o))
    const heard = vi.fn()
    const user = userEvent.setup()
    renderPage(<LeverageCard spec={spec} onRules={heard} />)
    expect(screen.queryByRole('table')).toBeNull() // nothing is claimed before it ran

    await user.click(screen.getByRole('button', { name: '20×' }))
    await user.click(screen.getByRole('button', { name: 'Test at 20×' }))
    expect(await screen.findByText(/^At 20×, 4 of \d+ trades were liquidated and the account ended at -/)).toBeInTheDocument()
    expect(ask).toHaveBeenCalledWith(spec, { leverage: 20, mode: 'isolated' })
    expect(heard).toHaveBeenCalledWith({ leverage: 20, mode: 'isolated' })

    const levels = screen.getByRole('table', { name: /at each leverage/ })
    expect(within(levels).getAllByRole('rowheader').map((h) => h.textContent)).toEqual(['1×', '3×', '5×', '10×', '20×'])
    expect(row('20×')).toHaveAttribute('aria-current', 'true')
    expect(row('20×')).toHaveTextContent('4 of')
    expect(row('20×')).toHaveTextContent('liquidated')
    expect(row('1×')).toHaveTextContent('none')
    expect(screen.getByText('Funding paid')).toBeInTheDocument()
    expect(screen.getByText(/terms for SOL of/)).toBeInTheDocument()
  })

  it('runs again when the rules change under an answer, and drops an older answer that comes late', async () => {
    const late: (() => void)[] = []
    vi.spyOn(perp, 'perpBacktest').mockImplementation((s, o) => new Promise((ok) => late.push(() => ok(answer(s, o)))))
    const user = userEvent.setup()
    const heard = vi.fn()
    function Page() {
      const [s, setS] = useState(spec)
      return (
        <>
          <button onClick={() => setS({ ...s, stopLossPct: (s.stopLossPct ?? 0) + 6 })}>retune</button>
          <LeverageCard spec={s} onRules={heard} />
        </>
      )
    }
    renderPage(<Page />)
    await user.click(screen.getByRole('button', { name: 'retune' }))
    expect(late).toHaveLength(0) // nothing on screen to keep true

    await user.click(screen.getByRole('button', { name: 'Test at 10×' }))
    late[0]()
    expect(await screen.findByText(/so the 10% stop never gets its turn/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'retune' }))
    await user.click(screen.getByRole('button', { name: 'retune' }))
    await waitFor(() => expect(late).toHaveLength(3))
    late[2]()
    expect(await screen.findByText(/so the 22% stop never gets its turn/)).toBeInTheDocument()
    late[1]()
    await waitFor(() => expect(heard).toHaveBeenCalledTimes(2))
    expect(screen.getByText(/so the 22% stop never gets its turn/)).toBeInTheDocument()
  })

  it('marks a leverage the venue does not offer', async () => {
    vi.spyOn(perp, 'perpBacktest').mockImplementation(async (s, o) => {
      const res = answer(s, o)
      res.perp.maxLeverage = 12
      res.perp.levels = res.perp.levels.map((l) => (l.leverage > 12 ? { ...l, allowed: false } : l))
      return res
    })
    renderPage(<LeverageCard spec={spec} onRules={() => {}} />)
    await userEvent.setup().click(screen.getByRole('button', { name: 'Test at 10×' }))
    await screen.findByRole('table', { name: /at each leverage/ })
    expect(row('20×')).toHaveTextContent('PopDEX allows at most 12×')
  })

  it('names a bad field beside it, sends nothing, and shows what the server refused', async () => {
    const ask = vi.spyOn(perp, 'perpBacktest').mockRejectedValue(new ApiError(400, 'bad_request', 'not enough history: the indicators need about 404 bars'))
    const user = userEvent.setup()
    renderPage(<LeverageCard spec={spec} onRules={() => {}} />)
    await user.click(screen.getByText('Margin, fees and funding'))
    const fee = screen.getByLabelText('Fee per side %')
    await user.type(fee, '9')
    expect(screen.getByText('Enter 0 to 1.')).toBeInTheDocument()
    expect(fee).toHaveAttribute('aria-invalid', 'true')
    expect(screen.getByRole('button', { name: 'Test at 10×' })).toBeDisabled()
    await user.clear(fee)
    expect(fee).toBeVisible() // the panel stays open once the error is gone
    await user.click(screen.getByRole('button', { name: 'Test at 10×' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('not enough history')
    expect(ask).toHaveBeenCalledTimes(1)
  })

  it('is not there for a listed stock that has no perpetual', () => {
    renderPage(<LeverageCard spec={{ ...spec, symbol: 'SE' }} onRules={() => {}} />)
    expect(screen.queryByText('The same rules with leverage')).toBeNull()
  })
})
