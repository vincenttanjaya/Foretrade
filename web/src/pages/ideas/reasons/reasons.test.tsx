import { screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import raw from '../../../../e2e/fixtures/reasons.json'
import { ApiError } from '../../../lib/api'
import { inDays, reasonsApi, type Reason, type ReasonChoices, type ReasonPage as Page } from '../../../lib/reasons'
import * as fx from '../../../test/fixtures'
import { creditsUsed, currentPath, renderPage, stubSession } from '../../../test/utils'
import { ReasonPage } from './ReasonPage'
import { ReasonsPage } from './ReasonsPage'
import { SaveReason } from './SaveReason'

const recorded = raw as unknown as { open: Reason[]; closed: Reason[]; choices: Record<string, ReasonChoices> }
const of = (symbol: string, over: Partial<Reason> = {}): Reason => ({ ...structuredClone([...recorded.open, ...recorded.closed].find((r) => r.symbol === symbol)!), ...over })
const page = (over: Partial<Page> = {}): Page => ({ reasons: recorded.open, open: 5, closed: 1, more: false, record: { right: 0, partly: 0, wrong: 1, unclear: 0 }, ...over })

const list = (data: Page, route = '/ideas/reasons') => {
  const read = vi.spyOn(reasonsApi, 'list').mockResolvedValue(data)
  return { read, ...renderPage(<ReasonsPage />, { route, path: '/ideas/reasons' }) }
}
const one = (r: Reason) => {
  const read = vi.spyOn(reasonsApi, 'one').mockResolvedValue({ reason: r })
  return { read, ...renderPage(<ReasonPage />, { route: `/ideas/reasons/${r.id}`, path: '/ideas/reasons/:id', routes: { '/ideas/reasons': <p>the list</p> } }) }
}
beforeEach(() => stubSession())

describe('my reasons', () => {
  it('says the state first, in words, and marks paper and real', async () => {
    list(page())
    const cards = await screen.findAllByRole('article')
    expect(cards.map((c) => c.textContent!.match(/^(Broken|Weakening|Can't tell|Still true)/)?.[0])).toEqual(['Broken', 'Weakening', "Can't tell", 'Still true', 'Still true'])
    const meta = cards.find((c) => c.textContent!.includes('Meta'))!
    expect(within(meta).getByText('Real')).toBeInTheDocument()
    expect(within(meta).getByText('Time to look')).toBeInTheDocument()
    expect(within(cards.find((c) => c.textContent!.includes('Microsoft'))!).getByText('Paper')).toBeInTheDocument()
  })

  it('counts the record without making a rate of a handful', async () => {
    const { read, user } = list(page())
    read.mockResolvedValue(page({ reasons: recorded.closed }))
    await user.click(await screen.findByRole('button', { name: 'Closed 1' }))
    expect(await screen.findByText(/right 0, partly right 0, wrong 1/)).toHaveTextContent('Too few to say')
    expect(read).toHaveBeenLastCalledWith({ show: 'closed' }, expect.anything())
    expect(screen.getByRole('article')).toHaveTextContent('I was wrong')
  })

  it('tells nothing saved from a failure', async () => {
    const { unmount } = list(page({ reasons: [], open: 0, closed: 0 }))
    expect(await screen.findByText('Write down why, while you still know.')).toBeInTheDocument()
    unmount()
    vi.spyOn(reasonsApi, 'list').mockRejectedValueOnce(new ApiError(500, 'internal', 'Something broke.')).mockResolvedValue(page())
    const { user } = renderPage(<ReasonsPage />, { route: '/ideas/reasons', path: '/ideas/reasons' })
    expect(await screen.findByText('Something broke.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findAllByRole('article')).toHaveLength(5)
  })
})

describe('one reason', () => {
  it('sets every figure then beside now, and says how each condition stands', async () => {
    one(of('PFE'))
    expect(await screen.findByText(/What you said would prove you wrong has happened/)).toBeInTheDocument()
    const row = within(screen.getByRole('table')).getByRole('row', { name: /Earnings per share/ })
    expect(row).toHaveTextContent('USD 2.54')
    expect(row).toHaveTextContent('30 Jun 2026')
    expect(row).toHaveTextContent('USD 2.21')
    expect(row).toHaveTextContent('30 Sep 2026')
    expect(row).toHaveTextContent('−13%worse')
    expect(within(screen.getByRole('region', { name: /wrong if/ })).getAllByText('Happened.')).toHaveLength(3)
    expect(screen.getByRole('region', { name: 'Warnings that changed' })).toHaveTextContent('Margins are shrinking: clear then, a warning now')
  })

  it('never shows an unknown figure as fine', async () => {
    one(of('MSFT'))
    const row = within(await screen.findByRole('table')).getByRole('row', { name: /Earnings per share/ })
    expect(row).toHaveTextContent('Now: Its shares split on 18 Dec 2026')
    expect(row).toHaveTextContent(/Unknown$/)
    expect(within(screen.getByRole('region', { name: /wrong if/ })).getByText("Can't tell.")).toBeInTheDocument()
    expect(screen.queryByText('Has not happened.')).not.toBeInTheDocument()
  })

  it('asks for a new day, and closes with an outcome', async () => {
    const r = of('META')
    const { user } = one(r)
    const review = vi.spyOn(reasonsApi, 'review').mockResolvedValue({ reason: { ...r, due: false, reviewOn: '2027-06-30', reviewedAt: '2026-12-24T00:00:00Z' } })
    await user.click(await screen.findByRole('button', { name: 'I looked at it' }))
    await user.click(screen.getByRole('button', { name: 'Ask me then' }))
    expect(review).toHaveBeenCalledWith(r.id, inDays(90))
    expect(await screen.findByText(/asks you again on 30 Jun 2027/)).toBeInTheDocument()

    const close = vi.spyOn(reasonsApi, 'close').mockResolvedValue({ reason: { ...r, closedAt: '2026-12-24T00:00:00Z', outcome: 'partly', happened: 'It grew.' } })
    await user.click(screen.getByRole('button', { name: 'Close it' }))
    const dialog = screen.getByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: 'Close it' }))
    expect(close).not.toHaveBeenCalled() // an outcome first
    await user.click(within(dialog).getByRole('radio', { name: 'Partly right' }))
    await user.type(within(dialog).getByLabelText('What happened?'), 'It grew.')
    await user.click(within(dialog).getByRole('button', { name: 'Close it' }))
    expect(close).toHaveBeenCalledWith(r.id, 'partly', 'It grew.')
    expect(await screen.findByText(/How it stood when you closed it/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'I looked at it' })).not.toBeInTheDocument()
  })

  it('charges for the words once and shows the ones that failed as failed', async () => {
    const r = of('PFE', { canNote: true, note: null })
    const { user, read } = one(r)
    const at = '2026-12-24T00:00:00Z'
    vi.spyOn(reasonsApi, 'explain').mockResolvedValue({ reason: { ...r, note: { status: 'running', text: '', at } }, credits: { ...fx.credits, used: 77 } })
    read.mockResolvedValue({ reason: { ...r, note: { status: 'failed', text: 'The AI could not write this. Your credit was given back.', at } } })
    await user.click(await screen.findByRole('button', { name: 'Explain the change · 1 credit' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Your credit was given back.')
    await waitFor(() => expect(creditsUsed()).toBe(String(fx.credits.used))) // read again after the refund
  })

  it('offers no AI where there is none, and leaves after a delete', async () => {
    const r = of('BTC', { canNote: false })
    const { user } = one(r)
    const remove = vi.spyOn(reasonsApi, 'remove').mockResolvedValue(undefined)
    await user.click(await screen.findByRole('button', { name: 'Delete this reason' }))
    expect(screen.queryByText('What changed, in words')).not.toBeInTheDocument()
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Delete' }))
    expect(remove).toHaveBeenCalledWith(r.id)
    await waitFor(() => expect(currentPath()).toBe('/ideas/reasons'))
  })
})

describe('saving one', () => {
  it('sends the words, the ticked conditions and the review day of a paper position', async () => {
    vi.spyOn(reasonsApi, 'choices').mockResolvedValue(recorded.choices.PFE)
    const save = vi.spyOn(reasonsApi, 'save').mockResolvedValue({ reason: of('PFE') })
    const { user } = renderPage(<SaveReason symbol="PFE" side="long" origin="paper" />)
    await user.click(screen.getByRole('button', { name: 'Save my reason for PFE' }))
    const d = within(screen.getByRole('dialog'))
    await user.type(await d.findByLabelText('Why do you hold it?'), 'Covered dividend.')
    await user.click(d.getByRole('checkbox', { name: 'The price closes below' }))
    const line = d.getByRole('textbox', { name: 'The price closes below, USD' })
    await user.clear(line)
    await user.click(d.getByRole('button', { name: 'Save my reason' }))
    expect(d.getByRole('alert')).toHaveTextContent('Give a number above zero')
    await user.type(line, '15')
    await user.click(d.getByText(/warnings appears/))
    await user.click(d.getByRole('checkbox', { name: 'Debt is heavy' }))
    await user.click(d.getByRole('button', { name: 'Save my reason' }))
    expect(save).toHaveBeenCalledWith({ symbol: 'PFE', side: 'long', origin: 'paper', words: 'Covered dividend.', reviewOn: inDays(90),
      conditions: [{ kind: 'price_below', value: 15 }, { kind: 'warning', key: 'debt' }] })
    expect(await screen.findByRole('heading', { name: 'Saved' })).toBeInTheDocument()
  })

  it('says why something cannot be checked, and keeps the words when the save is refused', async () => {
    const c = structuredClone(recorded.choices.PFE)
    Object.assign(c.conditions.find((x) => x.kind === 'earnings_fall')!, { why: 'The source has no full year of earnings per share.' })
    vi.spyOn(reasonsApi, 'choices').mockResolvedValue({ ...c, open: [{ id: 'r9', side: 'long', words: 'Older words.', state: 'broken' }] })
    vi.spyOn(reasonsApi, 'save').mockRejectedValue(new ApiError(409, 'conflict', 'You have 50 open reasons.'))
    const { user } = renderPage(<SaveReason symbol="PFE" side="long" origin="idea" />)
    await user.click(screen.getByRole('button', { name: 'Save my reason' }))
    const d = within(screen.getByRole('dialog'))
    const words = await d.findByLabelText('Why do you hold it, or want it?')
    expect(d.queryByRole('checkbox', { name: /Earnings per share/ })).not.toBeInTheDocument()
    expect(d.getByText(/no full year of earnings/)).toBeInTheDocument()
    expect(d.getByRole('link', { name: '“Older words.”' })).toHaveAttribute('href', '/ideas/reasons/r9')
    await user.type(words, 'Mine.')
    await user.click(d.getByRole('button', { name: 'Save my reason' }))
    expect(await d.findByRole('alert')).toHaveTextContent('You have 50 open reasons.')
    expect(words).toHaveValue('Mine.')
  })

  it('asks a free reason for its market and its direction', async () => {
    const choices = vi.spyOn(reasonsApi, 'choices').mockRejectedValueOnce(new ApiError(404, 'not_found', 'No such market.')).mockResolvedValue(recorded.choices.BTC)
    const { user } = renderPage(<SaveReason origin="free" label="Save a reason" />)
    await user.click(screen.getByRole('button', { name: 'Save a reason' }))
    const d = within(screen.getByRole('dialog'))
    await user.type(d.getByLabelText('Market'), 'nope{Enter}')
    expect(await d.findByRole('alert')).toHaveTextContent('No such market.')
    await user.clear(d.getByLabelText('Market'))
    await user.type(d.getByLabelText('Market'), 'btc{Enter}')
    expect(await d.findByText('Bitcoin')).toBeInTheDocument()
    await user.click(d.getByRole('button', { name: 'I gain if it falls' }))
    await waitFor(() => expect(choices).toHaveBeenLastCalledWith('BTC', 'short', expect.anything()))
  })
})
