import { act, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../../lib/api'
import type { JournalTrade } from '../../lib/journal'
import * as sure from '../../lib/sure'
import { journalTrade } from '../../test/journal'
import { calibrationOf } from '../../test/sure'
import { renderPage } from '../../test/utils'
import { HowSureYouWere, SureOnTrade } from './HowSure'

const said = (pct: number, won: number, n: number, over: Partial<JournalTrade> = {}) =>
  Array.from({ length: n }, (_, i) => journalTrade({ pnl: i < won ? 5 : -5, sure: { pct, at: '2026-12-15T09:00:00Z' }, ...over }))
const panel = (trades: JournalTrade[], account: 'paper' | 'real' = 'paper') => renderPage(<HowSureYouWere c={calibrationOf(trades)} account={account} />)
afterEach(() => vi.useRealTimers())

describe('the calibration', () => {
  it('waits for enough closed trades and says how many there are', () => {
    panel([...said(80, 4, 12), ...said(80, 0, 2, { status: 'open' })])
    expect(screen.getByText(/^12 closed trades have an answer\. From 20 on/)).toBeVisible()
    expect(screen.getByText('2 trades with an answer are still open and not counted.')).toBeVisible()
    expect(screen.queryByText(/When you said/)).toBeNull()
    expect(screen.queryByText(/%, likely/)).toBeNull()
  })

  it('says it in one sentence, with counts, ranges and the score', () => {
    panel([...said(80, 11, 20), ...said(60, 12, 22), ...said(90, 1, 3, { fundingMissing: true })])
    expect(screen.getByText('When you said 80%, it worked 55% of the time (11 of 20).')).toBeVisible()
    const row = (name: string) => within(screen.getByText(name).closest('li')!)
    expect(row('You said 80%').getByText('Worked 55% (11 of 20), likely 34% to 74%')).toBeVisible()
    expect(row('You said 80%').getByText('Less often than you said')).toBeVisible()
    expect(row('You said 60%').getByText('Can’t say yet')).toBeVisible()
    expect(row('You said 90%').getByText('Too few to say')).toBeVisible()
    expect(screen.getByText(/Saying 53%, your own average, every time would have scored .*It takes 50 trades/)).toBeVisible()
    expect(screen.getByText(/^For 3 trades some fees or the funding aren’t known/)).toBeVisible()
  })

  it('tells the real side where to answer', () => {
    panel([], 'real')
    expect(screen.getByText(/open trade’s page here, in the first hour/)).toBeVisible()
  })
})

describe('the answer on a trade', () => {
  const now = Date.parse('2026-12-18T12:00:00Z')
  const open = (over: Partial<JournalTrade> = {}) => journalTrade({ status: 'open', closedAt: null, sureUntil: '2026-12-18T12:03:00Z', ...over })

  it('can be given and taken back until its time is over, then it stands', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true, now })
    const t = open({ sure: { pct: 70, at: '2026-12-18T11:58:00Z' } })
    const put = vi.spyOn(sure, 'saySure').mockResolvedValue({ trade: t })
    const saved = vi.fn()
    const { user } = renderPage(<SureOnTrade trade={t} onSaved={saved} />)
    await user.click(screen.getByRole('button', { name: '50%' }))
    expect(put).toHaveBeenLastCalledWith(t.id, 50)
    expect(saved).toHaveBeenCalledWith(t)
    await user.click(screen.getByRole('button', { name: '70%' }))
    expect(put).toHaveBeenLastCalledWith(t.id, null)
    act(() => void vi.advanceTimersByTime(181_000))
    expect(screen.queryByRole('button')).toBeNull()
    expect(screen.getByText('You gave it a 70% chance that it closes with a profit after fees and funding. It is still open.')).toBeVisible()
  })

  it('says why an answer was not taken', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true, now })
    vi.spyOn(sure, 'saySure').mockRejectedValue(new ApiError(409, 'conflict', 'This trade changed just now.'))
    const { user } = renderPage(<SureOnTrade trade={open()} onSaved={() => {}} />)
    await user.click(screen.getByRole('button', { name: '50%' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('This trade changed just now.')
  })

  it('holds a closed trade’s answer against its result, and says nothing where there is none', () => {
    const at = { sure: { pct: 80, at: '2026-12-15T09:00:00Z' } }
    const { unmount } = renderPage(<SureOnTrade trade={journalTrade({ ...at, pnl: 0 })} onSaved={() => {}} />)
    expect(screen.getByText(/You gave it an 80% chance.* It didn’t\.$/)).toBeVisible()
    unmount()
    const { container } = renderPage(<SureOnTrade trade={journalTrade()} onSaved={() => {}} />)
    expect(container.querySelector('section')).toBeNull()
  })
})
