import { screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { line, proof, score } from '../../../e2e/fixtures/value-proof'
import { ApiError } from '../../lib/api'
import { valueApi, type IdeaProof } from '../../lib/value'
import { renderPage, stubSession } from '../../test/utils'
import { Proof } from './Proof'

const show = (over: { forward?: Partial<IdeaProof['forward']>; past?: Partial<IdeaProof['past']>; verdicts?: Partial<IdeaProof['verdicts']> } = {}) => {
  const p: IdeaProof = { ...proof, forward: { ...proof.forward, ...over.forward }, past: { ...proof.past, ...over.past }, verdicts: { ...proof.verdicts, ...over.verdicts } }
  vi.spyOn(valueApi, 'record').mockResolvedValue(p)
  return renderPage(<Proof />, { route: '/ideas', path: '/ideas' })
}
const box = () => screen.findByRole('region', { name: 'Has this worked?' })
beforeEach(() => stubSession())

describe('has this worked', () => {
  it('leads with what may be said about real picks, and shows every horizon and every pick', async () => {
    show()
    expect(await screen.findByText('Not enough to say: no 6-month result yet.')).toBeInTheDocument()
    expect(await box()).toHaveTextContent('6 picks since')
    const month = screen.getByRole('listitem', { name: 'After 1 month' })
    expect(month).toHaveTextContent('4 results')
    expect(month).toHaveTextContent('Against the rest of the list2 of 4 did better')
    expect(month).toHaveTextContent('Typical pick+0.4 points, no range yet')
    expect(month).toHaveTextContent('Too few to say.')
    expect(month).toHaveTextContent('1 from markets without an index here.')
    expect(screen.getByText('No results yet after 3, 6 and 12 months.')).toBeInTheDocument()
    const rows = within(screen.getByRole('table')).getAllByRole('row').slice(1).map((r) => r.textContent)
    expect(rows).toHaveLength(4)
    expect(rows[0]).toMatch(/Pfizer.*New/) // shown today: nothing has happened yet, which is not 0%
    expect(rows[2]).toMatch(/Moderna.*No longer trading.*-38\.2%/)
    expect(rows[3]).toMatch(/Maybank.*—None here/)
  })

  it('keeps the test on the past apart, with what is wrong with it beside the result', async () => {
    const { user } = show()
    await user.click(await screen.findByRole('button', { name: 'Test on the past' }))
    expect(screen.getByText(/run as if on 59 month ends from/)).toHaveTextContent('611 companies, 118 picks. 12 companies could not be read this time.')
    const year = screen.getByRole('listitem', { name: 'After 12 months' })
    expect(year).toHaveTextContent('90% range -9.4 to +15.0')
    expect(year).toHaveTextContent('1 stopped trading and counts at its last price')
    const gone = screen.getByText(/Only companies that still exist today are tested/).closest('li')!
    expect(gone).toHaveTextContent('Flatters the rules')
    expect(screen.queryByRole('table')).toBeNull() // no pick of the past is held up as an example
  })

  it.each([
    ['waiting', 'The test runs by itself after every company has been read.'],
    ['running', 'The test is running: 40 of 794 companies read.'],
    ['off', 'The daily read is switched off on this server'],
  ] as const)('says there is no result while the test is %s', async (state, text) => {
    const { user } = show({ past: { state, read: 40, lines: [], biases: [], judged: 0 } })
    await user.click(await screen.findByRole('button', { name: 'Test on the past' }))
    expect(screen.getByText('No result yet.')).toBeInTheDocument()
    expect(screen.getByText(new RegExp(text))).toBeInTheDocument()
    expect(screen.queryByText(/Why this is weaker proof/)).toBeNull()
  })

  it('says it plainly when the rules did worse', async () => {
    const text = 'Did worse than the rest of the list, by more than luck usually explains.'
    show({ forward: { status: 'worse', text, lines: [line(6, { n: 40, medianPct: -3, list: score({ n: 40, beat: 9, medianPct: -5, medianRange: [-8, -2], averagePct: -4, averageRange: [-7, -1], stretches: 6, status: 'worse', text }) })] } })
    expect(await screen.findAllByText(text)).toHaveLength(2)
    expect(screen.getByRole('listitem', { name: 'After 6 months' })).toHaveTextContent('We have no index for these markets.')
  })

  it('scores the verdicts of "Why is it down?"', async () => {
    show()
    expect(await box()).toHaveTextContent('9 verdicts from "Why is it down?" so far. 5 too young to test. 1 never scored')
    expect(await box()).toHaveTextContent('Called temporary1 of 2 came backCalled lasting0 of 1 came back')
    expect(screen.queryByText('After 12 months', { selector: 'p' })).toBeNull()
  })

  it('starts empty without a claim, and can be tried again after a failure', async () => {
    const read = vi.spyOn(valueApi, 'record').mockRejectedValueOnce(new ApiError(500, 'internal', 'Something broke.'))
      .mockResolvedValue({ ...proof, forward: { ...proof.forward, count: 0, since: '', picks: [], lines: [] }, verdicts: { ...proof.verdicts, count: 0, waiting: 0, other: 0, lines: [] } })
    const { user } = renderPage(<Proof />, { route: '/ideas', path: '/ideas' })
    await user.click(await screen.findByRole('button', { name: 'Try again' }))
    expect(await screen.findByText(/The record starts with the first stock/)).toBeInTheDocument()
    expect(screen.getByText(/No "Why is it down\?" verdict has been given yet/)).toBeInTheDocument()
    await waitFor(() => expect(read).toHaveBeenCalledTimes(2))
  })
})
