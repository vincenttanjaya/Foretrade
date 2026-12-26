import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import raw from '../../../e2e/fixtures/value.json'
import { proof } from '../../../e2e/fixtures/value-proof'
import { api, ApiError } from '../../lib/api'
import { fmtLocal, fmtTimes, valueApi, type Fit, type IdeaBoard, type IdeaNote, type IdeaStock } from '../../lib/value'
import * as fx from '../../test/fixtures'
import { renderPage, stubSession } from '../../test/utils'
import { Fundamentals } from './Fundamentals'
import { IdeaPage } from './IdeaPage'
import { IdeasPage } from './IdeasPage'

vi.mock('../../components/ui/LineChart', () => ({ LineChart: ({ series }: { series: { name: string }[] }) => <div>chart: {series.map((s) => s.name).join(', ')}</div> }))

const recorded = raw as unknown as { board: Omit<IdeaBoard, 'counts' | 'total'>; stocks: Record<string, IdeaStock> }
const COUNTS: Record<Fit, number> = { fits: 2, fits_warnings: 1, close: 1, no: 5, not_enough: 4 }
const board = (over: Partial<IdeaBoard> = {}): IdeaBoard => ({ ...recorded.board, counts: COUNTS, total: recorded.board.ideas.length, ...over })
const stock = (symbol: string, over: Partial<IdeaStock> = {}): IdeaStock => ({ ...structuredClone(recorded.stocks[symbol]), ...over })
const note = (over: Partial<IdeaNote> = {}): IdeaNote => ({ id: 'n1', symbol: 'META', status: 'running', createdAt: '2026-12-24T01:00:00Z', finishedAt: null,
  price: 93.7, priceDate: '2026-12-23', currency: 'USD', note: null, sources: [], error: '', credits: 3, refunded: false, ...over })
const claim = (text: string, sources: number[] = [1], by = '') => ({ text, by, sources })
const done = note({ status: 'done', finishedAt: '2026-12-24T01:02:00Z', sources: [{ title: 'Spending plan raised', url: 'https://example.com/a', source: 'Example Wire', publishedAt: null, read: true }],
  note: { whatHappened: [claim('It raised its spending plan.')], verdict: 'temporary', verdictWhy: claim('The outlook was kept.'), marketFears: [], provesRight: [],
    provesWrong: [claim('The outlook is cut.', [], 'the next report')], bearCase: claim('Returns may fall.', [1, 9]), thesis: { statement: 'Spending is temporary.', invalidation: 'The outlook is cut.' }, dropped: 2 } })

const list = (data: IdeaBoard, route = '/ideas') => {
  const ideas = vi.spyOn(valueApi, 'ideas').mockResolvedValue(data)
  return { ideas, ...renderPage(<IdeasPage />, { route, path: '/ideas' }) }
}
const one = (s: IdeaStock) => {
  const read = vi.spyOn(valueApi, 'stock').mockResolvedValue(s)
  return { read, ...renderPage(<IdeaPage />, { route: `/ideas/${s.symbol}`, path: '/ideas/:symbol' }) }
}
beforeEach(() => {
  stubSession()
  vi.spyOn(valueApi, 'record').mockResolvedValue(proof)
})

describe('the ideas list', () => {
  it('ranks as the server does, shows three separate answers and the warnings, and says what is not known', async () => {
    const { ideas } = list(board())
    const cards = await screen.findAllByRole('article')
    expect(cards.map((c) => c.getAttribute('aria-label')).slice(0, 3)).toEqual(['Pfizer', 'Meta', 'Alphabet'])
    expect(cards[1]).toHaveTextContent('Good businessYes7/7')
    expect(cards[1]).toHaveTextContent('CheapYes5/5')
    expect(cards[1]).toHaveTextContent('New shares dilute owners')
    const unread = cards.find((c) => c.getAttribute('aria-label') === 'Amazon')!
    expect(unread).toHaveTextContent('Not enough data')
    expect(unread).toHaveTextContent('Yahoo Finance serves no prices for this listing.')
    expect(unread).not.toHaveTextContent('P/E')
    expect(ideas).toHaveBeenCalledWith(expect.objectContaining({ fit: 'ideas', limit: 30 }), expect.anything())
    expect(screen.getByText(/Whether these rules pick winners is not proven/)).toBeInTheDocument()
    expect(await screen.findByRole('heading', { name: 'Has this worked?' })).toBeInTheDocument()
  })

  it('keeps its filters in the address and asks for exactly those', async () => {
    const { ideas, user } = list(board(), '/ideas?show=no&sector=Chips')
    await screen.findAllByRole('article')
    expect(ideas).toHaveBeenLastCalledWith(expect.objectContaining({ fit: 'no', sector: 'Chips' }), expect.anything())
    await user.click(screen.getByRole('button', { name: /^All/ }))
    await user.click(screen.getByRole('button', { name: 'Saved' }))
    await waitFor(() => expect(ideas).toHaveBeenLastCalledWith(expect.objectContaining({ fit: undefined, saved: true }), expect.anything())) // whether it fits or not
    await user.click(screen.getByRole('button', { name: /^All/ }))
    await user.click(screen.getByRole('button', { name: 'Trades as a perpetual' }))
    await user.selectOptions(screen.getByLabelText('Order'), 'pe')
    await user.type(screen.getByLabelText('Search by name or symbol'), ' micron ')
    await waitFor(() => expect(ideas).toHaveBeenLastCalledWith(expect.objectContaining({ fit: undefined, perp: true, sort: 'pe', q: 'micron', sector: 'Chips' }), expect.anything()))
  })

  it('says that nothing fits, and offers the ones that fall short', async () => {
    const { ideas, user } = list(board({ ideas: [], total: 0 }))
    expect(await screen.findByText('Nothing fits today.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /See what falls short/ }))
    await waitFor(() => expect(ideas).toHaveBeenLastCalledWith(expect.objectContaining({ fit: 'no' }), expect.anything()))
  })

  it('tells a list nobody has read yet from an empty one, and a failure from both', async () => {
    const { unmount } = list(board({ ideas: [], total: 0, read: 0 }))
    expect(await screen.findByText('No company has been read yet.')).toBeInTheDocument()
    unmount()
    const ideas = vi.spyOn(valueApi, 'ideas').mockRejectedValueOnce(new ApiError(500, 'internal', 'Something broke.')).mockResolvedValue(board())
    const { user } = renderPage(<IdeasPage />, { route: '/ideas', path: '/ideas' })
    await user.click(await screen.findByRole('button', { name: 'Try again' }))
    expect(await screen.findByRole('article', { name: 'Pfizer' })).toBeInTheDocument()
    expect(ideas).toHaveBeenCalledTimes(3) // one before, the failure, the retry
  })

  it('saves only once the server agrees', async () => {
    const save = vi.spyOn(valueApi, 'save').mockRejectedValueOnce(new ApiError(500, 'internal', 'No.')).mockResolvedValue({ at: '2026-12-24T00:00:00Z', price: 1, currency: 'USD' })
    const { user } = list(board())
    await user.click(await screen.findByRole('button', { name: 'Save Pfizer' }))
    expect(await screen.findByText('No.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save Pfizer' }))
    expect(await screen.findByRole('button', { name: 'Remove Pfizer from saved' })).toHaveAttribute('aria-pressed', 'true')
    expect(save).toHaveBeenCalledTimes(2)
  })
})

describe('one stock', () => {
  it('shows every check, the case against, and the leverage warning once with its own numbers', async () => {
    const s = stock('META')
    one(s)
    expect(await screen.findByRole('heading', { level: 1, name: 'Meta' })).toBeInTheDocument()
    for (const [q, part] of [['Is the business still good?', s.business], ['Is it cheap?', s.cheap], ['Is it under pressure?', s.pressure]] as const) {
      const card = screen.getByRole('region', { name: q })
      expect(within(card).getAllByRole('listitem')).toHaveLength(part.checks.length)
      expect(card).toHaveTextContent(`${part.passed} of ${part.passed + part.failed} checks passed`)
    }
    const against = screen.getByRole('region', { name: 'Is it cheap for a good reason?' })
    expect(within(against).getByRole('img', { name: 'Warning' })).toBeInTheDocument()
    expect(against).toHaveTextContent('The diluted share count rose 4.6% in a year.')
    expect(against).toHaveTextContent('Look these up yourself')
    expect(screen.getAllByText(/a 5% fall takes the whole margin/)).toHaveLength(1)
    const holding = screen.getByRole('region', { name: 'Holding it with leverage' })
    expect(within(holding).getByRole('row', { name: /^5% 20× and above 21% 54%$/ })).toBeInTheDocument()
    expect(within(holding).getByRole('row', { name: /^10% 10× and above/ })).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Every number, its date and its source' })).toHaveTextContent('public by about 29 Nov 2026')
  })

  it('says why a stock cannot be judged, without a P/E or a leverage claim', async () => {
    one(stock('AMZN'))
    expect(await screen.findByText(/It cannot be judged yet\. Yahoo Finance serves no prices/)).toBeInTheDocument()
    expect(screen.queryByText('Holding it with leverage')).not.toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Is it cheap?' })).not.toBeInTheDocument()
  })

  it('has a place for a symbol with no company behind it', async () => {
    vi.spyOn(valueApi, 'stock').mockRejectedValue(new ApiError(404, 'not_found', 'nope'))
    renderPage(<IdeaPage />, { route: '/ideas/btc', path: '/ideas/:symbol' })
    expect(await screen.findByText('No company accounts for BTC.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Try again' })).not.toBeInTheDocument()
  })
})

describe('why is it down?', () => {
  it('names the price first, polls until it is written, cites its sources and never invents one', async () => {
    const ask = vi.spyOn(valueApi, 'askWhy').mockResolvedValue({ note: note(), credits: { ...fx.credits, used: 3 } })
    const read = vi.spyOn(valueApi, 'note').mockResolvedValue(done)
    const { user } = one(stock('META'))
    await user.click(await screen.findByRole('button', { name: /Ask why it is down · 3 credits/ }))
    expect(ask).toHaveBeenCalledWith('META')
    const why = await screen.findByRole('region', { name: 'Why is it down?' })
    await waitFor(() => expect(why).toHaveTextContent('Looks temporary'))
    expect(read).toHaveBeenCalledWith('n1')
    expect(why).toHaveTextContent('against a price of USD 93.70')
    expect(why).toHaveTextContent('Watch: the next report.')
    expect(why).toHaveTextContent('2 claims were left out')
    const cited = within(why).getAllByRole('link', { name: 'Source 1: Spending plan raised' })
    expect(cited).toHaveLength(3)
    expect(cited[0]).toHaveAttribute('href', 'https://example.com/a')
    expect(within(why).queryByRole('link', { name: /Source 9/ })).not.toBeInTheDocument()
    expect(why).toHaveTextContent('Simulated · not financial advice')
  })

  it('says that a failed note cost nothing and lets the reader ask again', async () => {
    one(stock('META', { note: note({ status: 'failed', error: 'No recent coverage of Meta could be found. Your credits were returned.', refunded: true }) }))
    const why = await screen.findByRole('region', { name: 'Why is it down?' })
    expect(why).toHaveTextContent('No recent coverage of Meta could be found. Your credits were returned.')
    expect(within(why).getByRole('button', { name: /Ask again · 3 credits/ })).toBeEnabled()
  })

  it('shows a refusal in words and keeps the button', async () => {
    vi.spyOn(valueApi, 'askWhy').mockRejectedValue(new ApiError(409, 'conflict', 'News search is not set up on this server.'))
    const { user } = one(stock('META'))
    await user.click(await screen.findByRole('button', { name: /Ask why/ }))
    expect(await screen.findByRole('alert')).toHaveTextContent('News search is not set up on this server.')
    expect(screen.getByRole('button', { name: /Ask why/ })).toBeEnabled()
  })

  it('tracks the thesis in one tap, says what it costs, and holds the 300-character limit', async () => {
    vi.spyOn(api, 'assets').mockResolvedValue({ assets: [{ ...fx.assets[0], symbol: 'META', name: 'Meta' }] }) // only what the app trades can be reviewed
    const review = vi.spyOn(valueApi, 'review').mockResolvedValue({ alert: fx.schedule() })
    const { user } = one(stock('META', { note: done }))
    const track = await screen.findByRole('region', { name: 'Track this thesis' })
    expect(track).toHaveTextContent('2 AI credits per run')
    const button = within(track).getByRole('button', { name: 'Track this thesis' })
    fireEvent.change(within(track).getByLabelText('Thesis'), { target: { value: '🪙'.repeat(301) } })
    expect(button).toBeDisabled()
    fireEvent.change(within(track).getByLabelText('Thesis'), { target: { value: ' Spending is temporary. ' } })
    await user.click(button)
    expect(review).toHaveBeenCalledWith('META', { statement: 'Spending is temporary.', invalidation: 'The outlook is cut.' })
    expect(await within(track).findByRole('link', { name: 'See it in Automations' })).toHaveAttribute('href', '/automations')
  })

  it('stops polling once the note is written', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const read = vi.spyOn(valueApi, 'note').mockResolvedValueOnce(note()).mockResolvedValue(done)
      one(stock('META', { note: note() }))
      await screen.findByText(/Reading the news/)
      await act(() => vi.advanceTimersByTimeAsync(4000))
      await screen.findByText('Looks temporary')
      await act(() => vi.advanceTimersByTimeAsync(20_000))
      expect(read).toHaveBeenCalledTimes(2)
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('the fundamentals card', () => {
  it('sums a company up for the trade page and links to every check', async () => {
    vi.spyOn(valueApi, 'stock').mockResolvedValue(stock('META'))
    renderPage(<Fundamentals symbol="META" />, { route: '/trade/META', path: '/trade/:symbol' })
    const card = await screen.findByRole('region', { name: 'Meta fundamentals' })
    expect(card).toHaveTextContent('Its own median P/E31.7×')
    expect(within(card).getByRole('link', { name: /Every check/ })).toHaveAttribute('href', '/ideas/META')
  })

  it('is absent for a coin and one quiet line on a failure', async () => {
    vi.spyOn(valueApi, 'stock').mockRejectedValueOnce(new ApiError(404, 'not_found', 'nope')).mockRejectedValueOnce(new ApiError(500, 'internal', 'boom'))
    const { container, unmount } = renderPage(<Fundamentals symbol="BTC" className="fund" />, { route: '/trade/BTC', path: '/trade/:symbol' })
    await waitFor(() => expect(container.querySelector('.fund')).toBeNull())
    unmount()
    renderPage(<Fundamentals symbol="META" />, { route: '/trade/META', path: '/trade/:symbol' })
    expect(await screen.findByText("The company's accounts couldn't be loaded.")).toBeInTheDocument()
  })
})

it('writes a price in its own currency and a multiple without false precision', () => {
  expect(fmtLocal(272000, 'KRW')).toBe('KRW 272,000')
  expect(fmtLocal(104.5, 'USD')).toBe('USD 104.50')
  expect(fmtLocal(0, 'HKD')).toBe('—')
  expect([fmtTimes(15.97), fmtTimes(103.4), fmtTimes(null)]).toEqual(['16.0×', '103×', '—'])
})
