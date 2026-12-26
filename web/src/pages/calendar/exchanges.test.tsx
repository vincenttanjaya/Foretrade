import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { changed } from '../../../e2e/mock-exchanges'
import { changedWhen, stoppedText, termsOf } from '../../lib/exchanges'
import * as fx from '../../test/fixtures'
import { ExchangeChanges } from './ExchangeChanges'

afterEach(() => vi.unstubAllGlobals())
const answer = (body: unknown, status = 200) => vi.stubGlobal('fetch', async () => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } }))
const show = () => render(<MemoryRouter><ExchangeChanges /></MemoryRouter>)

describe('what changed on the exchanges', () => {
  it('shows the first few with what is theirs marked, then all', async () => {
    answer(changed)
    show()
    const list = await screen.findByRole('list', { name: 'Changes' })
    expect(screen.getByText(/PopDEX could not be read since/)).toBeInTheDocument()
    const rows = [...list.children] as HTMLElement[]
    expect(rows).toHaveLength(6)
    expect(rows[0]).toHaveTextContent(/^NVDAPopDEXStricterYoursMaximum leverage 20× → 10×/)
    expect(rows[1]).not.toHaveTextContent(/Yours|Stricter|Looser/)
    expect(within(rows[3]).queryByRole('link')).toBeNull() // no page for it here
    await userEvent.click(screen.getByRole('button', { name: 'Show all 7' }))
    expect(list.children).toHaveLength(7)
  })
  it('says so when nothing changed, and when it could not be read', async () => {
    answer({ exchanges: changed.exchanges.slice(0, 1), changes: [] })
    show()
    expect(await screen.findByText(/^No change seen yet/)).toBeInTheDocument()
  })
  it('never shows a failure as no change', async () => {
    answer({ error: { code: 'internal', message: 'Something broke.' } }, 500)
    show()
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(screen.queryByText(/No change seen/)).toBeNull()
  })
})

it('dates terms and changes', () => {
  const nvda = fx.perpRules.symbols.NVDA
  expect(termsOf({ ...nvda, asOf: '2026-12-24' })).toBe('PopDEX terms of Dec 24, 2026')
  expect(termsOf({ ...nvda, venue: 'Binance', asOf: '2026-11-30' })).toBe('Binance terms of Nov 30, 2026')
  expect(termsOf({ ...nvda, asOf: undefined })).toBe('')
  expect(stoppedText(nvda)).toBeNull()
  expect(stoppedText({ ...nvda, status: 'delisted' })).toContain('no longer lists NVDAUSDT')
  expect(changedWhen({ ...changed.changes[0], from: '2027-01-06T01:00:00Z', at: '2027-01-06T01:10:00Z' })).toMatch(/^On Jan \d, 2027$/)
})
