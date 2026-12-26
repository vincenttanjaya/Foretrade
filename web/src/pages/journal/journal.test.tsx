import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { Link } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError } from '../../lib/api'
import { fmtHold, fmtR, groupKey, journal, type NotePatch } from '../../lib/journal'
import { charts } from '../../test/chart'
import { exitReview, exitSummary } from '../../test/exits'
import * as fx from '../../test/fixtures'
import { countsOf, fillsOf, journalTrade, journalTrades, note, reviewOf, SETUPS, statsOf, weekOf } from '../../test/journal'
import { creditsUsed, currentPath, renderPage, stubSession } from '../../test/utils'
import { Calendar } from './Calendar'
import { JournalPage } from './JournalPage'
import { JournalPrompt } from './JournalPrompt'
import { JournalTradePage } from './JournalTradePage'
import { chartWindow, fillMarkers } from './TradeChart'

const page = (trades = journalTrades(34), over = {}) => {
  stubSession()
  vi.spyOn(journal, 'stats').mockImplementation(async () => statsOf(trades, countsOf(trades), over))
  vi.spyOn(journal, 'trades').mockImplementation(async (f = {}) => ({ trades: trades.filter((t) => !f.from || t.closedAt?.startsWith(f.from)).slice(0, 5), nextCursor: null, total: trades.length, counts: countsOf(trades), measuring: 0, skipped: 0 }))
}
const open = (route = '/journal') => renderPage(<JournalPage />, { route, path: '/journal', routes: { '/journal/trades/:id': <JournalTradePage /> } })
beforeEach(() => { // the exit review has its own tests (exit.test.tsx)
  vi.spyOn(journal, 'exit').mockResolvedValue({ exit: exitReview() })
  vi.spyOn(journal, 'exits').mockResolvedValue(exitSummary([]))
})
afterEach(() => vi.useRealTimers())

describe('words', () => {
  it('writes holding times, R and group keys for a reader', () => {
    expect([fmtHold(30), fmtHold(2100), fmtHold(9000), fmtHold(3600 * 50)]).toEqual(['under a minute', '35m', '2h 30m', '2d 2h'])
    expect([fmtR(1.24), fmtR(-0.51), fmtR(-0.02), fmtR(null)]).toEqual(['+1.2R', '-0.5R', '0.0R', '—'])
    expect([groupKey('setup', 'none'), groupKey('hour', '9'), groupKey('hold', '<15m'), groupKey('symbol', 'ETH')]).toEqual(['No setup tag', '09:00 to 09:59', 'Under 15 min', 'ETH'])
  })
})

describe('JournalPage', () => {
  it('says a small sample is too early and shows ranges', async () => {
    page(journalTrades(8))
    open()
    expect(await screen.findByText('Too early to judge.')).toBeVisible()
    expect(screen.getByText('8 closed trades')).toBeVisible()
    expect(screen.getAllByText(/^likely /).length).toBeGreaterThan(1)
    expect(screen.getByRole('button', { name: 'Paper account' })).toHaveAttribute('aria-pressed', 'true')
  })

  it('names what is not counted and a record one trade carries', async () => {
    const [win, a, b] = [journalTrade({ id: 'p_w', pnl: 500 }), journalTrade({ id: 'p_a', pnl: -100 }), journalTrade({ id: 'p_b', pnl: -120 })]
    page([win, a, b, journalTrade({ id: 'p_c', status: 'reset', beforeReset: true, r: null })], { skipped: 2 })
    open()
    expect(await screen.findByText(/^One trade makes the whole profit: without ETH \(\+\$500\.00\) the result is -\$220\.00/)).toBeVisible()
    expect(screen.getByText(/1 trade was still open when you reset the account/)).toBeVisible()
    expect(screen.getByText(/2 fills close something bought before this history starts/)).toBeVisible()
    expect(screen.getByLabelText('Account history')).toBeVisible()
  })

  it('switches between paper and real, never showing one as the other', async () => {
    const paper = journalTrades(4)
    const real = [journalTrade({ id: 'r_1', account: 'real', venue: 'binance', pnl: -64 })]
    stubSession()
    const stats = vi.spyOn(journal, 'stats').mockImplementation(async (f = {}) => statsOf(f.account === 'real' ? real : paper, countsOf(paper, real)))
    vi.spyOn(journal, 'trades').mockImplementation(async (f = {}) => ({ trades: f.account === 'real' ? real : paper, nextCursor: null, total: 1, counts: countsOf(paper, real), measuring: 0, skipped: 0 }))
    const { user } = open()
    await user.click(await screen.findByRole('button', { name: 'Real accounts' }))
    expect(await screen.findByText('Real money')).toBeVisible()
    await waitFor(() => expect(screen.getByText('1 closed trade')).toBeVisible())
    expect(stats).toHaveBeenLastCalledWith(expect.objectContaining({ account: 'real' }), expect.anything())
    expect(currentPath()).toBe('/journal?account=real')
  })

  it('names the exchange a real account is read from, and says when its key stopped working', async () => {
    const account = { name: 'Main', venue: 'binance' as const, since: '2026-11-02T00:00:00Z', reading: false, limited: false, problem: '', syncedAt: null }
    page([journalTrade({ id: 'r_1', account: 'real', venue: 'Binance', fundingMissing: true })], { account: 'real', accounts: [account, { ...account, name: 'Second', venue: 'bitget', problem: 'key_refused' }, { ...account, name: 'Notes', venue: 'manual' }] })
    open('/journal?account=real')
    const list = await screen.findByRole('list', { name: 'Real accounts read' })
    expect(list).toHaveTextContent('Main (Binance): trades from')
    expect(list).toHaveTextContent('Second (Bitget): Foretrade can’t use its key now, so newer trades are missing. Open My trades to see why.')
    expect(list).toHaveTextContent('Notes (typed in by you)')
    expect(screen.getByText(/^1 trade has funding costs that aren’t known/)).toBeVisible()
  })

  it('says how to add a real account, and what is missing from the real figures', async () => {
    const real = [
      journalTrade({ id: 'r_1', account: 'real', venue: 'Main', feesMissing: true }),
      journalTrade({ id: 'r_2', account: 'real', venue: 'Main', status: 'partial', partial: true, closedAt: null, exit: null, pnl: 999 }),
    ]
    page([], { account: 'real' })
    const { unmount } = open('/journal?account=real')
    expect(await screen.findByRole('link', { name: 'Add a real account' })).toHaveAttribute('href', '/live')
    expect(screen.getByText(/a key from Binance or Bitget that can only read/)).toBeVisible()
    expect(screen.queryByText(/never asks for a key\./)).toBeNull()
    unmount()
    page(real, { account: 'real', unverified: 1, accounts: [{ name: 'Main', venue: 'popdex', since: '2026-11-02T00:00:00Z', reading: true, limited: false, problem: '', syncedAt: null }] })
    open('/journal?account=real')
    expect(await screen.findByText(/its past is still being read/)).toBeVisible()
    expect(screen.getByText('1 closed trade')).toBeVisible()
    expect(screen.getByText(/^1 trade is over, but some of its fills are missing/)).toBeVisible()
    expect(screen.getByText(/^1 trade paid fees in another coin/)).toBeVisible()
    expect(screen.getByText(/can’t tell if an older part is missing/)).toBeVisible()
    const row = await screen.findByRole('link', { name: /Fills missing/ })
    expect(row).toHaveTextContent('Not known')
    expect(row).not.toHaveTextContent('999')
  })

  it('filters by a day from the calendar and loads older trades', async () => {
    page()
    const list = vi.spyOn(journal, 'trades')
    const { user } = open()
    const day = await screen.findByRole('button', { name: /^Thursday, December 17: (made|lost) / })
    await user.click(day)
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({ from: '2026-12-17', to: '2026-12-17', status: 'closed' }), expect.anything())
    expect(await screen.findByRole('heading', { name: 'Thursday, December 17' })).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'All days' }))
    expect(await screen.findByRole('heading', { name: 'Your trades' })).toBeVisible()
  })

  it('keeps the loaded trades when an older page fails, then adds it', async () => {
    const trades = journalTrades(8)
    page(trades)
    const list = vi.spyOn(journal, 'trades').mockImplementation(async ({ before } = {}) => {
      const from = before ? trades.findIndex((t) => t.id === before) + 1 : 0
      const rows = trades.slice(from, from + 5)
      return { trades: rows, nextCursor: from + 5 < trades.length ? rows.at(-1)!.id : null, total: trades.length, counts: countsOf(trades), measuring: 0, skipped: 0 }
    })
    const { user } = open()
    const more = await screen.findByRole('button', { name: 'Load more' })
    expect(screen.getByText('5 of 9')).toBeVisible()
    list.mockRejectedValueOnce(new ApiError(500, 'internal', 'Something went wrong.'))
    await user.click(more)
    await user.click(await screen.findByRole('button', { name: 'Try again' }))
    await waitFor(() => expect(screen.queryByText('5 of 9')).toBeNull())
    expect(screen.getAllByRole('link', { name: /held/ })).toHaveLength(9)
  })
})

describe('Patterns', () => {
  it('shows evidence with every habit and warns about luck', async () => {
    page()
    const { user } = open('/journal?tab=patterns')
    const card = (await screen.findByRole('heading', { name: 'You hold losers longer than winners' })).closest('li')!
    expect(card).toHaveTextContent('Costing you')
    expect(card).toHaveTextContent('Losers are held 4.2 times as long')
    expect(within(card as HTMLElement).getAllByRole('link')).toHaveLength(3)
    expect(screen.getByText(/some will look good or bad by luck alone/)).toBeVisible()
    await user.selectOptions(screen.getByLabelText('Break down by'), 'side')
    expect(screen.getAllByText(/too few to judge|trades$/).length).toBeGreaterThan(0)
  })
})

describe('Reviews', () => {
  it('starts a review, waits for it and shows it with its trades', async () => {
    const trades = journalTrades(34)
    page(trades)
    const week = weekOf(trades, '2026-12-14')
    const running = reviewOf(week, { status: 'running', review: null })
    const read = vi.spyOn(journal, 'week').mockResolvedValue(week)
    vi.spyOn(journal, 'reviews').mockResolvedValue({ reviews: [], nextCursor: null })
    const start = vi.spyOn(journal, 'startReview').mockImplementation(async () => {
      read.mockResolvedValue({ ...week, reviews: [running] })
      return { review: running, credits: { ...fx.credits, used: 77 } }
    })
    const { user } = open('/journal?tab=reviews')
    await user.click(await screen.findByRole('button', { name: /Write my review · 2 credits/ }))
    expect(start).toHaveBeenCalledWith('paper', '2026-12-14')
    expect(await screen.findByText(/Reading your week/)).toBeVisible()
    expect(creditsUsed()).toBe('77')
    expect(screen.queryByRole('button', { name: /Write/ })).toBeNull()
    read.mockResolvedValue({ ...week, reviews: [reviewOf(week)] })
    act(() => void document.dispatchEvent(new Event('visibilitychange')))
    const article = await screen.findByRole('article', { name: 'Written review' })
    expect(within(article).getByText('Change this next week')).toBeVisible()
    expect(within(article).getAllByRole('link')[0]).toHaveAttribute('href', `/journal/trades/${week.trades[0].id}`)
  })

  it('says why a review failed and that nothing was charged', async () => {
    const trades = journalTrades(8)
    page(trades)
    const week = weekOf(trades, '2026-12-14')
    vi.spyOn(journal, 'week').mockResolvedValue({ ...week, reviews: [reviewOf(week, { status: 'failed', review: null, error: 'The AI could not finish this review. Your credits were given back.' })] })
    vi.spyOn(journal, 'reviews').mockResolvedValue({ reviews: [], nextCursor: null })
    vi.spyOn(journal, 'startReview').mockRejectedValue(new ApiError(429, 'ai_quota', "You have used today's AI credits. They reset at 00:00 UTC."))
    const { user } = open('/journal?tab=reviews')
    expect(await screen.findByText(/Your credits were given back/)).toBeVisible()
    await user.click(screen.getByRole('button', { name: /Write my review/ }))
    expect(await screen.findByRole('alert')).toHaveTextContent(/credits/)
  })
})

describe('a trade and its note', () => {
  const show = (t = journalTrade()) => {
    stubSession()
    vi.spyOn(api, 'candles').mockResolvedValue({ candles: [{ t: Date.parse(t.openedAt) / 1000 - 900, o: 1, h: 1, l: 1, c: 1, v: 1 }] })
    vi.spyOn(journal, 'trade').mockResolvedValue({ trade: t, fills: fillsOf(t), levels: [], setups: SETUPS })
    return renderPage(<JournalTradePage />, { route: `/journal/trades/${t.id}`, path: '/journal/trades/:id' })
  }

  it('shows the facts, the best and worst moment, and the fills on the chart', async () => {
    show()
    expect(await screen.findByRole('heading', { level: 1, name: 'ETH long' })).toBeVisible()
    expect(screen.getByText('Paper')).toBeVisible()
    expect(screen.getByText(/75% of the best move kept/)).toBeVisible()
    await screen.findByRole('img', { name: /average in \$4,000\.00, average out \$4,060\.00, first stop \$3,960\.00/ })
    expect(charts.at(-1)!.series[0].markers.map((m) => m.text)).toEqual(['Buy', 'Sell'])
  })

  it('never says "no stop" of an account that does not record them', async () => {
    show(journalTrade({ stop: null, stopFrom: '', stopsKnown: false, riskUsd: null, r: null, excursion: { status: 'unknown', reason: 'symbol', bar: '', best: null, worst: null, bestPct: null, worstPct: null, bestR: null, worstR: null, keptPct: null } }))
    expect(await screen.findByText('First stop')).toBeVisible()
    expect(screen.getByText('First stop').nextSibling).toHaveTextContent('Not recorded')
    expect(screen.getByText(/Foretrade has no prices for this market/)).toBeVisible()
  })

  it('shows no result for a real trade whose fills are missing', async () => {
    show(journalTrade({ id: 'r_1', account: 'real', venue: 'Main', status: 'partial', partial: true, closedAt: null, exit: null, pnl: 999, r: null, fundingMissing: true }))
    expect(await screen.findByText('Real money · Main')).toBeVisible()
    expect(screen.getByText('Result not known')).toBeVisible()
    expect(screen.getByText(/none of it counts in your statistics/)).toBeVisible()
    expect(screen.queryByText(/999/)).toBeNull()
    expect(screen.getByText('Funding').nextSibling).toHaveTextContent('Not known')
  })

  it('saves taps at once, typing after a pause, and keeps what a failed save held', async () => {
    const saved: NotePatch[] = []
    const { user } = show()
    const save = vi.spyOn(journal, 'note').mockImplementation(async (_, p) => (saved.push(p), { trade: journalTrade({ note: note(p as object) }) }))
    await user.click(await screen.findByRole('button', { name: 'Breakout' }))
    await waitFor(() => expect(saved).toEqual([{ setup: 'Breakout' }]))
    save.mockRejectedValueOnce(new ApiError(0, 'network', 'Cannot reach the server.'))
    fireEvent.change(screen.getByLabelText('Notes'), { target: { value: 'Too early' } })
    fireEvent.blur(screen.getByLabelText('Notes'))
    expect(await screen.findByRole('alert')).toHaveTextContent('What you wrote is still here')
    await user.click(screen.getByRole('button', { name: 'Calm' })) // the next save carries the failed one along
    await waitFor(() => expect(saved.at(-1)).toEqual({ text: 'Too early', feeling: 'calm' }))
    expect(screen.getByLabelText('Notes')).toHaveValue('Too early')
    fireEvent.change(screen.getByLabelText('Stop price'), { target: { value: '-5' } })
    expect(screen.getByText('Type a price above zero.')).toBeVisible()
  })

  it('saves the last words typed when the page is left', async () => {
    const { user: _, unmount } = show()
    const save = vi.spyOn(journal, 'note').mockResolvedValue({ trade: journalTrade() })
    fireEvent.change(await screen.findByLabelText('Notes'), { target: { value: 'Leaving' } })
    unmount()
    expect(save).toHaveBeenCalledWith(expect.any(String), { text: 'Leaving' })
  })
})

describe('JournalPrompt', () => {
  const portfolioWith = (...symbols: string[]) => ({ ...fx.portfolio, revision: (fx.portfolio.revision ?? 0) + 10 - symbols.length, positions: symbols.map((symbol) => ({ ...fx.portfolio.positions[0], symbol })) })
  beforeEach(() => { vi.spyOn(journal, 'note').mockResolvedValue({ trade: journalTrade() }) })

  it('asks after a position disappears, not when one opens', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const { portfolio } = stubSession({ portfolio: portfolioWith('ETH', 'BTC') })
    const ask = vi.spyOn(journal, 'prompt').mockResolvedValue({ trade: null, setups: SETUPS })
    renderPage(<JournalPrompt />, { route: '/today' })
    await waitFor(() => expect(ask).toHaveBeenCalledTimes(1)) // a close from before the page was opened
    portfolio.mockResolvedValue({ portfolio: portfolioWith('BTC') })
    ask.mockResolvedValue({ trade: journalTrade({ pnl: -40 }), setups: SETUPS })
    await act(() => vi.advanceTimersByTimeAsync(30_000))
    await act(() => vi.advanceTimersByTimeAsync(5_000))
    expect(ask).toHaveBeenCalledTimes(2)
    expect(await screen.findByRole('heading', { name: 'How was that ETH trade?' })).toBeVisible()
  })

  it('asks one thing at a time and saves each tap', async () => {
    stubSession()
    vi.spyOn(journal, 'prompt').mockResolvedValue({ trade: journalTrade(), setups: SETUPS })
    const { user } = renderPage(<JournalPrompt />, { route: '/today' })
    await user.click(await screen.findByRole('button', { name: 'Breakout' }))
    expect(screen.getByRole('heading', { name: /How did you feel/ })).toHaveFocus()
    expect(screen.queryByRole('button', { name: 'Breakout' })).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Skip' }))
    vi.mocked(journal.note).mockRejectedValueOnce(new ApiError(0, 'network', 'Cannot reach the server.'))
    await user.click(screen.getByRole('button', { name: 'Good decision' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('That could not be saved')
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('Saved in your journal.')).toBeVisible()
    expect(vi.mocked(journal.note).mock.calls.map(([, p]) => p)).toEqual([{ setup: 'Breakout' }, { rating: 'good' }, { rating: 'good' }])
  })

  it('counts skipping every question as "not now"', async () => {
    stubSession()
    vi.spyOn(journal, 'prompt').mockResolvedValue({ trade: journalTrade({ note: note({ setup: 'Breakout' }) }), setups: SETUPS })
    const { user } = renderPage(<JournalPrompt />, { route: '/today' })
    expect(await screen.findByText('1 of 2')).toBeVisible() // the setup is known already
    await user.click(screen.getByRole('button', { name: 'Skip' }))
    await user.click(screen.getByRole('button', { name: 'Skip' }))
    expect(vi.mocked(journal.note).mock.calls.map(([, p]) => p)).toEqual([{ skipped: true }])
    expect(screen.queryByRole('complementary')).toBeNull()
  })

  it('waits while the page under it needs the space', async () => {
    stubSession()
    const ask = vi.spyOn(journal, 'prompt').mockResolvedValue({ trade: journalTrade(), setups: SETUPS })
    const { user } = renderPage(<><Link to="/today">leave</Link><JournalPrompt /></>, { route: '/practice', path: '*' })
    await waitFor(() => expect(ask).toHaveBeenCalled())
    await act(async () => {})
    expect(screen.queryByRole('complementary')).toBeNull()
    await user.click(screen.getByRole('link', { name: 'leave' }))
    expect(screen.getByRole('complementary')).toBeVisible()
  })

  it('remembers "Not now"', async () => {
    stubSession()
    vi.spyOn(journal, 'prompt').mockResolvedValue({ trade: journalTrade(), setups: SETUPS })
    const { user } = renderPage(<JournalPrompt />, { route: '/today' })
    await user.click(await screen.findByRole('button', { name: 'Not now' }))
    expect(journal.note).toHaveBeenCalledWith(journalTrade().id, { skipped: true })
    expect(screen.queryByRole('complementary')).toBeNull()
  })

  it('can be switched off for good without touching the tags', async () => {
    stubSession()
    vi.spyOn(journal, 'prompt').mockResolvedValue({ trade: journalTrade(), setups: ['Mine'] })
    vi.spyOn(journal, 'settings').mockResolvedValue({ settings: { setups: ['Mine'], prompt: true } })
    const save = vi.spyOn(journal, 'saveSettings').mockResolvedValue({ settings: { setups: ['Mine'], prompt: false } })
    const { user } = renderPage(<JournalPrompt />, { route: '/today' })
    await user.click(await screen.findByRole('button', { name: "Don't ask again" }))
    await waitFor(() => expect(screen.queryByRole('complementary')).toBeNull())
    expect(save).toHaveBeenCalledWith({ setups: ['Mine'], prompt: false })
  })

  it('stays away when the journal cannot be reached', async () => {
    stubSession()
    const ask = vi.spyOn(journal, 'prompt').mockRejectedValue(new ApiError(404, 'not_found', 'Not found.'))
    renderPage(<JournalPrompt />, { route: '/today' })
    await waitFor(() => expect(ask).toHaveBeenCalled())
    expect(screen.queryByRole('complementary')).toBeNull()
    expect(screen.queryByRole('alert')).toBeNull()
  })
})

describe('Calendar and chart helpers', () => {
  it('writes the sign on every day and stops at the first and the current month', () => {
    renderPage(<Calendar days={[{ date: '2026-11-30', pnl: -1250, trades: 2, wins: 0 }, { date: '2026-12-01', pnl: 40, trades: 1, wins: 1 }]} today="2026-12-18" picked="" onPick={() => {}} />)
    expect(screen.getByRole('button', { name: 'Tuesday, December 1: made $40.00 in 1 trade' })).toHaveTextContent('+$40')
    expect(screen.getByRole('button', { name: 'Next month' })).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: 'Previous month' }))
    expect(screen.getByRole('button', { name: 'Monday, November 30: lost $1,250.00 in 2 trades' })).toHaveTextContent('−$1.3K')
    expect(screen.getByRole('button', { name: 'Previous month' })).toBeDisabled()
  })

  it('picks a bar size that fits the trade and never asks past the present', () => {
    expect(chartWindow('2026-12-01T00:00:00Z', '2026-12-01T10:00:00Z', Date.parse('2026-12-18T00:00:00Z'))).toMatchObject({ interval: '15m' })
    expect(chartWindow('2026-12-01T00:00:00Z', '2026-12-05T00:00:00Z', Date.parse('2026-12-18T00:00:00Z')).interval).toBe('1h')
    const year = chartWindow('2025-12-01T00:00:00Z', null, Date.parse('2026-12-18T00:00:00Z'))
    expect(year.interval).toBe('1d')
    expect(year.before).toBeLessThanOrEqual(Date.parse('2026-12-19T00:00:00Z') / 1000)
  })

  it('draws the slices of one order as one arrow', () => {
    const f = { qty: 1, price: 1, fee: 0, feeOther: '', source: '', stop: null, target: null, note: '' }
    const bars = [0, 900, 1800].map((t) => ({ t, o: 1, h: 1, l: 1, c: 1, v: 1 }))
    const at = (s: number) => new Date(s * 1000).toISOString()
    const m = fillMarkers([{ ...f, id: 'a', side: 'buy', at: at(910) }, { ...f, id: 'b', side: 'buy', at: at(920) }, { ...f, id: 'c', side: 'sell', at: at(1900) }, { ...f, id: 'd', side: 'sell', at: at(-5) }], bars, { up: 'u', down: 'd' })
    expect(m.map((x) => [x.time, x.text])).toEqual([[900, 'Buy'], [1800, 'Sell']])
  })
})
