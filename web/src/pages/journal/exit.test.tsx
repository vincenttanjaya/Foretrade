import { screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { journal, type ExitReview, type ExitSummary } from '../../lib/journal'
import { exitInWindow, exitReview, exitSummary, liquidated, verdictOf } from '../../test/exits'
import { journalTrade, journalTrades } from '../../test/journal'
import { renderPage, stubSession } from '../../test/utils'
import { ExitCard, ExitPanel } from './Exit'

const card = (exit: ExitReview, trade = journalTrade(liquidated())) => {
  stubSession()
  vi.spyOn(journal, 'exit').mockResolvedValue({ exit })
  return renderPage(<ExitCard trade={trade} />)
}
const panel = (s: ExitSummary) => {
  stubSession()
  vi.spyOn(journal, 'exits').mockResolvedValue(s)
  return renderPage(<ExitPanel filter={{}} revision={0} known={new Map()} />)
}
const row = (text: string | RegExp) => within(screen.getByText(text).closest('li')!)

describe('ExitCard', () => {
  it('shows the days, the ladder and which of it is an estimate', async () => {
    card(exitReview())
    expect(await screen.findByText('The leverage took you out')).toBeVisible()
    expect(screen.getAllByText('Estimate')).toHaveLength(2)
    expect(row('1 trading day later').getByText('$224.00 less had it lasted')).toBeVisible()
    expect(row('20 trading days later').getByText(/already liquidated/)).toBeVisible()
    expect(row('At 5x').getByText('+$612.40')).toBeVisible()
    expect(row('At 10x').getByText('Would have been liquidated on Nov 12, 2026')).toBeVisible()
    expect(row('At 20x, as you had it').getByText('Liquidated on Nov 9, 2026')).toBeVisible()
  })

  it('says not yet for days to come and unknown for a missing price, never a number', async () => {
    const x = exitInWindow()
    x.days[0] = { ...x.days[1], day: 1, status: 'unknown' }
    card(x)
    expect(await screen.findByText('Too soon to say')).toBeVisible()
    expect(row('1 trading day later').getByText('Unknown')).toBeVisible()
    expect(row('5 trading days later').getByText('Not yet')).toBeVisible()
    expect(screen.getByRole('heading', { name: /until now/ })).toBeVisible()
  })

  it('shows no result where it can’t tell whether the position would have lasted', async () => {
    const own = { leverage: 0, status: 'unknown' as const, at: null, pnl: 0, margin: 0, real: false }
    card(exitReview({ verdict: verdictOf('unknown'), own, rungs: [{ ...own, leverage: 5, status: 'unclear' }], days: exitReview().days.map((d) => ({ ...d, held: 'unknown' as const })) }), journalTrade({ account: 'real', leverage: null }))
    expect(await screen.findByText('Not known', { selector: 'p' })).toBeVisible()
    expect(row('At your own leverage').getByText('Unknown')).toBeVisible()
    expect(row('At 5x').getByText('Too close to tell from these prices')).toBeVisible()
    expect(screen.queryByText('$0.00')).toBeNull()
    expect(row('20 trading days later').getByText(/not known if your position would have lasted/)).toBeVisible()
  })

  it('offers another try when the prices could not be read', async () => {
    const { user } = card(exitReview({ status: 'pending', verdict: verdictOf('unknown', { title: 'Not known yet', text: 'The prices could not be read just now.' }), rungs: [], asOf: null, notes: [] }))
    await user.click(await screen.findByRole('button', { name: 'Try again' }))
    expect(journal.exit).toHaveBeenCalledTimes(2)
  })
})

describe('ExitPanel', () => {
  it('holds the verdicts back until there are 20', async () => {
    panel(exitSummary(journalTrades(30)))
    expect(await screen.findByText('Too early to tell.')).toBeVisible()
    expect(screen.queryByRole('list', { name: 'Verdicts' })).toBeNull()
    expect(screen.queryByRole('region', { name: 'By leverage' })).toBeNull()
    expect(screen.getByText(/ended less than 20 trading days ago/)).toBeVisible()
  })

  it('gives shares with their range, and holds each leverage to its own 20', async () => {
    const s = exitSummary(journalTrades(60))
    s.leverage[0] = { key: '11x-20x', trades: 24, early: false, verdicts: { leverage: 15, stock: 9 } }
    panel(s)
    const list = await screen.findByRole('list', { name: 'Verdicts' })
    expect(within(list).getAllByText(/likely \d+% to \d+%/)).toHaveLength(5)
    const by = within(screen.getByRole('region', { name: 'By leverage' }))
    expect(by.getByText('The price went against you: 9 · The leverage was the problem: 15')).toBeVisible()
    expect(by.getByText('Too few to judge. It takes 20.')).toBeVisible()
  })
})
