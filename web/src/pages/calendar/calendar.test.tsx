import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { addDays, byDay, certaintyText, dangerText, eventTime, localDay, monday, movesText, relativeDay, shownDay, type Calendar, type CalendarEvent } from '../../lib/calendar'
import raw from '../../../e2e/fixtures/calendar.json'
import { CalendarPage } from './CalendarPage'
import { EventNotice, UpcomingEvents } from './UpcomingEvents'

const events = raw.events as unknown as CalendarEvent[]
const by = (id: string) => structuredClone(events.find((e) => e.id.startsWith(id))!)
const nvda = by('earnings:NVDA')
const tsm = by('earnings:TSM')
const cpi = by('cpi:2027-01-13')

describe('days and words', () => {
  it('counts days without a time zone', () => {
    expect(addDays('2027-03-13', 2)).toBe('2027-03-15') // over the US clock change
    expect(monday('2027-01-10')).toBe('2027-01-04')
    expect(monday('2027-01-04')).toBe('2027-01-04')
    expect(relativeDay('2027-01-05', '2027-01-04')).toBe('Tomorrow')
    expect(relativeDay('2027-01-12', '2027-01-04')).toBe('in 8 days')
  })
  it("puts an event on the reader's day, and one without an hour on its own", () => {
    expect(shownDay(cpi, '2027-01-04', '2027-01-17', '2027-01-04')).toBe(localDay(cpi.at))
    expect(shownDay(by('boj'), '2027-01-18', '2027-01-31', '2027-01-04')).toBe('2027-01-22')
    expect(shownDay(cpi, '2027-01-18', '2027-01-31', '2027-01-04')).toBe('')
  })
  it('never leaves an estimate out while its window is open', () => {
    // Likeliest Jan 14, window Jan 11 to 17.
    expect([tsm.day, tsm.from, tsm.to]).toEqual(['2027-01-14', '2027-01-11', '2027-01-17'])
    const at = (from: string, to: string, today: string) => shownDay(tsm, from, to, today)
    expect(at('2027-01-04', '2027-01-17', '2027-01-04')).toBe('2027-01-14')
    expect(at('2027-01-04', '2027-01-11', '2027-01-04')).toBe('2027-01-11') // a range that ends before the likeliest day
    expect(at('2027-01-04', '2027-01-17', '2027-01-16')).toBe('2027-01-16') // the likeliest day passed without a report
    expect(at('2027-01-04', '2027-01-10', '2027-01-04')).toBe('')
    expect(at('2027-01-18', '2027-01-31', '2027-01-18')).toBe('')
    expect(byDay([tsm], '2027-01-18', '2027-01-31')).toEqual([])
  })
  it('says how it moved and what that does to a position', () => {
    expect(movesText(nvda)).toBe('Moved 7.1% on the median of its last 6 reports')
    expect(movesText(cpi)).toMatch(/^S&P 500 moved \d\.\d% on the median of the last 8$/)
    expect(dangerText(nvda)).toEqual({ text: 'Your paper long is liquidated 6.1% away. A usual report moves it further than that.', past: true })
    expect(dangerText({ ...nvda, liquidation: { held: 'real', side: 'long', leverage: 20, pct: -1.2 } })).toEqual({ text: 'Your real long is past its liquidation price.', past: true })
    const far = { ...nvda, liquidation: { held: '' as const, side: 'long' as const, leverage: 5, pct: 18 } }
    expect(dangerText(far)).toEqual({ text: 'At 5× a new long is liquidated 18.0% away. None of those reports moved it that far.', past: false })
    const once = { ...far, moves: { ...nvda.moves!, largestPct: -19 } }
    expect(dangerText(once)!.text).toContain('the largest one did not')
    expect(dangerText({ ...far, moves: null })!.text).toContain("isn't known")
  })
  it('names what is not certain', () => {
    expect(certaintyText(tsm)).toBe('Estimate: Jan 11 to Jan 17')
    expect(certaintyText({ ...nvda, at: '2099-01-12T21:00:00Z' })).toBe('May still move')
    expect(certaintyText({ ...nvda, at: '2020-01-12T21:00:00Z' })).toBe('') // over: it moved nowhere
    expect(eventTime(nvda)).toMatch(/^after /)
    expect(eventTime(tsm)).toBe('')
  })
})

let calls: { method: string; url: string; body: unknown }[]
let answer: (url: string) => Partial<Calendar> | number
const empty: Calendar = { from: '', to: '', events: [], holding: [], watching: [], reports: [], missing: [], reminders: false }

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'], now: new Date('2027-01-04T15:00:00Z') })
  calls = []
  answer = () => ({ events: events.filter((e) => e.day < '2027-01-19' && e.day > '2027-01-02'), holding: ['MSFT', 'NVDA', 'TSM'], reports: [
    { symbol: 'NVDA', name: 'Nvidia', state: 'listed', why: '', event: nvda },
    { symbol: 'MSFT', name: 'Microsoft', state: 'unknown', why: 'Nobody says.', event: null },
  ] })
  vi.stubGlobal('fetch', async (input: string, init?: RequestInit) => {
    const url = String(input), method = init?.method ?? 'GET'
    if (url.includes('/terms-changes')) return new Response('{"exchanges":[],"changes":[]}', { headers: { 'Content-Type': 'application/json' } })
    calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined })
    const a = method === 'GET' ? answer(url) : url.endsWith('reminders') ? 500 : { symbol: 'MSFT' }
    if (typeof a === 'number') return new Response(JSON.stringify({ error: { code: 'internal', message: 'Something broke.' } }), { status: a, headers: { 'Content-Type': 'application/json' } })
    return new Response(JSON.stringify(method === 'GET' ? { ...empty, ...a } : a), { headers: { 'Content-Type': 'application/json' } })
  })
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})
const show = (ui: React.ReactNode, at = '/calendar') => render(<MemoryRouter initialEntries={[at]}>{ui}</MemoryRouter>)

describe('CalendarPage', () => {
  it('asks for two weeks and a day around them, and names held symbols without a date', async () => {
    show(<CalendarPage />)
    const unknown = await screen.findByRole('region', { name: 'Report dates not known' })
    expect(within(unknown).getByRole('button')).toHaveTextContent('MSFTheldAdd date')
    expect(unknown).toHaveTextContent('Nobody says. Look it up')
    expect(calls[0].url).toContain('/api/calendar?from=2027-01-03&to=2027-01-18')
    expect(screen.getByRole('heading', { name: 'Jan 4 to Jan 17' })).toBeInTheDocument()
  })
  it('tells a date nobody lists from one that was not read yet', async () => {
    const no = (symbol: string, why: string) => ({ symbol, name: symbol, state: 'unknown' as const, why, event: null })
    answer = () => ({ holding: ['TSLA'], reports: [no('MSFT', 'Nobody lists it.'), no('TSLA', 'Not read yet.'), no('NVDA', 'Not read yet.')] })
    show(<CalendarPage />)
    expect(await screen.findByRole('region', { name: 'Report dates not known' })).toHaveTextContent('TSLA, NVDA: Not read yet. MSFT: Nobody lists it. Look it up')
  })
  it('saves a date the reader found and reads again', async () => {
    HTMLDialogElement.prototype.showModal = function () { this.open = true }
    HTMLDialogElement.prototype.close = function () { this.open = false; this.dispatchEvent(new Event('close')) }
    const user = userEvent.setup({ advanceTimers: () => {} })
    show(<CalendarPage />)
    await user.click(await screen.findByRole('button', { name: /MSFT/ }))
    const day = screen.getByLabelText('Day, where it is listed')
    await user.type(day, '2027-01-27')
    await user.selectOptions(screen.getByLabelText('Time'), 'after')
    await user.click(screen.getByRole('button', { name: 'Save date' }))
    await waitFor(() => expect(calls.filter((c) => c.method === 'GET')).toHaveLength(2))
    expect(calls.find((c) => c.method === 'PUT')).toMatchObject({ body: { day: '2027-01-27', session: 'after' } })
    expect(screen.queryByRole('dialog')).toBeNull()
  })
  it('puts the switch back when it could not be saved', async () => {
    const user = userEvent.setup({ advanceTimers: () => {} })
    show(<CalendarPage />)
    const box = await screen.findByRole('checkbox', { name: /Remind me/ })
    await user.click(box)
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(box).not.toBeChecked()
  })
  it('says so when it did not load, and tries again', async () => {
    answer = () => 500
    const user = userEvent.setup({ advanceTimers: () => {} })
    show(<CalendarPage />)
    await screen.findByText("The calendar didn't load.")
    answer = () => ({})
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    expect((await screen.findAllByText('Nothing in these two weeks.')).length).toBeGreaterThan(0)
  })
})

describe('EventNotice', () => {
  it("names the symbol's report before a big release, and what a usual one does", async () => {
    vi.setSystemTime(new Date('2027-01-11T15:00:00Z'))
    show(<EventNotice symbol="NVDA" />)
    const line = await screen.findByRole('link')
    expect(line).toHaveTextContent(/^Nvidia reports results (tomorrow|in 2 days), after .+\. Usual move 7\.1%; your liquidation is 6\.1% away\.$/)
    expect(line).toHaveAttribute('href', '/calendar')
  })
  it('gives an estimate as its window', async () => {
    vi.setSystemTime(new Date('2027-01-11T15:00:00Z'))
    answer = () => ({ events: [tsm] })
    show(<EventNotice symbol="TSM" />)
    expect(await screen.findByRole('link')).toHaveTextContent('probably reports between Jan 11 and Jan 17 (estimate).')
  })
  it('is silent about small things, and about a date nobody knows unless it is held', async () => {
    const unknown = { symbol: 'AAPL', name: 'Apple', state: 'unknown' as const, why: '', event: null }
    answer = () => ({ events: [by('ppi'), by('opex')], reports: [unknown] })
    const { unmount } = show(<EventNotice symbol="AAPL" />)
    await waitFor(() => expect(calls).toHaveLength(1))
    await new Promise((r) => setTimeout(r, 20))
    expect(screen.queryByRole('link')).toBeNull()
    unmount()
    answer = () => ({ reports: [unknown], holding: ['AAPL'] })
    show(<EventNotice symbol="AAPL" />)
    expect(await screen.findByRole('link')).toHaveTextContent("You hold AAPL, and its next report date isn’t known.")
  })
})

describe('UpcomingEvents', () => {
  it("asks for the reader's own without symbols and names the unknown ones", async () => {
    show(<UpcomingEvents days={14} limit={2} />)
    expect(await screen.findByText(/Report date not known: MSFT\./)).toBeInTheDocument()
    expect(screen.getAllByRole('listitem')).toHaveLength(2)
    expect(calls[0].url).toContain('mine=true')
  })
  it('says when it failed instead of "nothing coming"', async () => {
    answer = () => 500
    show(<UpcomingEvents symbols={['NVDA']} />)
    expect(await screen.findByText(/didn’t load/)).toBeInTheDocument()
    expect(screen.queryByText(/No known report/)).toBeNull()
  })
})
