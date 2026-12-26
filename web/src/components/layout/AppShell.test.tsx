import { act, render, screen, waitFor, within } from '@testing-library/react'
import { lazy } from 'react'
import { Route, Routes } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import { api } from '../../lib/api'
import * as fx from '../../test/fixtures'
import { currentPath, renderPage, stubSession } from '../../test/utils'
import { AppShell, PageHeader } from './AppShell'
import { NAV } from './nav'

function Boom(): never {
  throw new Error('chunk failed')
}
const Never = lazy(() => new Promise<never>(() => {}))

const shell = (
  <Routes>
    <Route element={<AppShell />}>
      <Route path="boom" element={<Boom />} />
      <Route path="slow" element={<Never />} />
      <Route path="*" element={<p>page body</p>} />
    </Route>
  </Routes>
)

const rail = () => screen.getAllByRole('navigation', { name: 'Primary' })[0]
const creditsPill = () => document.querySelector('[aria-describedby="credits-tip"]')!
// jsdom keeps the native popover menu closed (no popover API), so its items count as hidden.
const menu = { hidden: true }

describe('AppShell', () => {
  it('lists every area once in the grouped rail, and four with More in the bottom bar', async () => {
    stubSession()
    renderPage(shell, { route: '/news' })
    const navs = screen.getAllByRole('navigation', { name: 'Primary' })
    expect(navs).toHaveLength(2) // rail (md+) and bottom tab bar (< md)
    const links = (within: HTMLElement) => [...within.querySelectorAll('a')].map((a) => `${a.textContent} ${a.getAttribute('href')}`)
    const groups = within(navs[0]).getAllByRole('group').map((g) => [g.getAttribute('aria-label'), links(g)])
    expect(groups).toEqual([
      ['Start', ['Today /today', 'Agent /']],
      ['Trade', ['Trade /trade/BTC', 'Perps /board', 'My trades /live', 'Hold /hold', 'Risk /risk', 'Practice /practice']],
      ['Research', ['Ideas /ideas', 'Screener /screener', 'News /news', 'Calendar /calendar', 'Signals /signals', 'Forecasts /forecasts']],
      ['Automate', ['Strategies /strategies', 'Automations /automations', 'Portfolios /portfolios']],
      ['Me', ['Journal /journal', 'My rules /account/rules', 'Account /account']],
    ])
    expect(links(navs[1])).toEqual(['Today /today', 'Trade /trade/BTC', 'Ideas /ideas', 'My trades /live'])
    expect(navs[1]).toHaveClass('grid-cols-5') // no horizontal scroll on a phone
    expect(within(navs[1]).getByRole('button')).toHaveAccessibleName('More, now on News')
    expect(screen.getByText('page body')).toBeInTheDocument()
    await screen.findByText('$100,194.00')
  })

  it('opens every page from More, in two taps, and closes behind the choice', async () => {
    stubSession()
    const { user } = renderPage(shell, { route: '/live' })
    const bar = screen.getAllByRole('navigation', { name: 'Primary' })[1]
    const more = within(bar).getByRole('button', { name: 'More' })
    expect(more).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByRole('navigation', { name: 'All pages' })).toBeNull()

    await user.click(more)
    const sheet = screen.getByRole('dialog', { name: 'All pages' })
    expect(more).toHaveAttribute('aria-expanded', 'true')
    expect(within(sheet).getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual(NAV.flatMap((g) => g.items.map((i) => i.to)))
    expect(within(sheet).getByRole('link', { name: 'My trades' })).toHaveAttribute('aria-current', 'page')
    await user.click(within(sheet).getByRole('link', { name: 'My rules' }))
    expect(currentPath()).toBe('/account/rules')
    expect(screen.queryByRole('dialog')).toBeNull()

    const again = within(bar).getByRole('button', { name: 'More, now on My rules' })
    await user.click(again)
    await user.click(screen.getByRole('button', { name: 'Close' }))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(currentPath()).toBe('/account/rules')
    await waitFor(() => expect(document.title).toBe('My rules · Foretrade'))
  })

  it.each([
    ['/chat/c1', 'Agent', 'Agent'],
    ['/trade/7203.T', 'Trade', 'Trade'],
    ['/live', 'My trades', 'My trades'],
    ['/hold?symbol=NVDA', 'Hold', 'Holding planner'],
    ['/risk?book=paper', 'Risk', 'Risk of everything together'],
    ['/practice/r1', 'Practice', 'Practice'],
    ['/ideas/2330.TW', 'Ideas', 'Conviction ideas'],
    ['/screener?filter=deep', 'Screener', 'Asia screener'],
    ['/calendar', 'Calendar', 'Calendar'],
    ['/journal', 'Journal', 'Journal'],
    ['/journal/trades/t1', 'Journal', 'Journal'],
    ['/account/rules', 'My rules', 'My rules'],
    ['/account', 'Account', 'Paper account'],
  ])('knows the area and the title of %s', async (route, label, title) => {
    stubSession()
    renderPage(shell, { route })
    const current = within(rail()).getAllByRole('link').filter((a) => a.getAttribute('aria-current') === 'page')
    expect(current.map((a) => a.textContent)).toEqual([label])
    expect(document.title).toBe(`${title} · Foretrade`)
    expect(screen.getByRole('banner')).toHaveTextContent(title)
    await act(async () => {})
  })

  it('leaves the badge and the balance to the items on Today, which is about both kinds of money', async () => {
    const { portfolio } = stubSession()
    renderPage(shell, { route: '/today' })
    await waitFor(() => expect(portfolio).toHaveBeenCalled())
    await act(async () => {})
    expect(document.title).toBe('Today · Foretrade')
    expect(screen.getByRole('banner')).not.toHaveTextContent(/paper trading|paper equity|real/i)
    expect(within(screen.getByRole('banner')).getByRole('link', { name: 'Ask the agent' })).toHaveAttribute('href', '/')
  })

  it('never shows the paper badge or balance on the page of real trades', async () => {
    const { portfolio } = stubSession()
    renderPage(shell, { route: '/live' })
    await waitFor(() => expect(portfolio).toHaveBeenCalled())
    await act(async () => {})
    const bar = screen.getByRole('banner')
    expect(within(bar).getByTitle('Your real trades. Foretrade can read them and can never trade them.')).toHaveTextContent('REAL · READ ONLY')
    expect(bar).not.toHaveTextContent(/paper trading|paper equity|\$100,194/i)
  })

  it('titles the signals board and highlights it in the rail', async () => {
    stubSession()
    renderPage(shell, { route: '/signals' })
    expect(within(rail()).getByRole('link', { name: 'Signals' })).toHaveAttribute('aria-current', 'page')
    expect(document.title).toBe('Signals board (momentum screen) · Foretrade')
    await screen.findByText('$100,194.00')
  })

  it('highlights the current area and titles the page after it', async () => {
    stubSession()
    const { user } = renderPage(shell, { route: '/news' })
    expect(within(rail()).getByRole('link', { name: 'News' })).toHaveAttribute('aria-current', 'page')
    expect(within(rail()).getByRole('link', { name: 'Agent' })).not.toHaveAttribute('aria-current')
    expect(document.title).toBe('Market wire · Foretrade')
    expect(screen.getByRole('banner')).toHaveTextContent('Market wire')

    await user.click(within(rail()).getByRole('link', { name: 'Forecasts' }))
    expect(currentPath()).toBe('/forecasts')
    expect(document.title).toBe('Forecast desk · Foretrade')
    await screen.findByText('$100,194.00')
  })

  it('treats /chat/:id as the Agent and falls back to the app name elsewhere', async () => {
    stubSession()
    const { unmount } = renderPage(shell, { route: '/chat/c1' })
    expect(within(rail()).getByRole('link', { name: 'Agent' })).toHaveAttribute('aria-current', 'page')
    await screen.findByText('$100,194.00')
    unmount()
    expect(document.title).toBe('Foretrade')
    renderPage(shell, { route: '/elsewhere' })
    expect(document.title).toBe('Foretrade')
    await screen.findByText('$100,194.00')
  })

  it('shows the paper badge, the equity pill with total P&L, and the credits pill', async () => {
    stubSession()
    renderPage(shell, { route: '/' })
    expect(screen.getByTitle('Simulated fills only. Nothing executes on a real venue.')).toHaveTextContent('PAPER TRADING')
    const equity = (await screen.findByText('$100,194.00')).closest('a')!
    expect(equity).toHaveAttribute('href', '/account')
    expect(equity).toHaveTextContent('Paper equity$100,194.00▲up 0.19%')
    await waitFor(() => expect(creditsPill()).toHaveTextContent('482 cr'))
    expect(screen.getByRole('tooltip')).toHaveTextContent('Daily AI credits, resets 00:00 UTC')
    expect(creditsPill().querySelector('.bg-accent')).not.toBeNull() // plenty left
  })

  it('turns the credits dot red under 10% left', async () => {
    stubSession()
    vi.spyOn(api, 'me').mockResolvedValue({ user: fx.user, credits: { ...fx.credits, used: 460 } })
    renderPage(shell, { route: '/' })
    await waitFor(() => expect(creditsPill()).toHaveTextContent('40 cr'))
    expect(creditsPill().querySelector('.bg-down')).not.toBeNull()
    await screen.findByText('$100,194.00')
  })

  it('draws an empty credits bar when the daily limit is 0', async () => {
    stubSession()
    vi.spyOn(api, 'me').mockResolvedValue({ user: fx.user, credits: { ...fx.credits, limit: 0, used: 0 } })
    renderPage(shell, { route: '/' })
    expect(await screen.findByText('0 / 0')).toBeInTheDocument()
    expect(screen.getByText('0 / 0').closest('.rounded-lg')!.querySelector<HTMLElement>('.bg-accent')!.style.width).toBe('0%')
    await screen.findByText('$100,194.00')
  })

  it('shows placeholders until the portfolio and credits load', () => {
    vi.spyOn(api, 'me').mockReturnValue(new Promise(() => {}))
    vi.spyOn(api, 'portfolio').mockReturnValue(new Promise(() => {}))
    vi.spyOn(api, 'assets').mockReturnValue(new Promise(() => {}))
    renderPage(shell, { route: '/' })
    expect(screen.getByRole('link', { name: 'Paper equity' })).not.toHaveTextContent('$')
    expect(screen.getByText('—')).toBeInTheDocument()
  })

  it('toggles the theme', async () => {
    stubSession()
    const { user } = renderPage(shell, { route: '/' })
    await user.click(screen.getAllByRole('button', { name: 'Switch to dark theme' })[0])
    expect(document.documentElement.dataset.theme).toBe('dark')
    expect(screen.getAllByRole('button', { name: 'Switch to light theme' }).length).toBeGreaterThan(0)
    await user.click(screen.getByRole('button', { name: 'Light theme', ...menu })) // the phone menu entry
    expect(document.documentElement.dataset.theme).toBe('light')
    await screen.findByText('$100,194.00')
  })

  it('has a user menu with the account, today’s credits and log out', async () => {
    stubSession()
    const logout = vi.spyOn(api, 'logout').mockResolvedValue(undefined)
    const { user } = renderPage(shell, { route: '/' })
    expect(await screen.findByText('demo@example.com')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Account menu' })).toHaveTextContent('DT')
    expect(screen.getByText('482 / 500')).toBeInTheDocument()

    await user.click(screen.getByRole('link', { name: 'Paper account', ...menu }))
    expect(currentPath()).toBe('/account')

    await user.click(screen.getByRole('button', { name: 'Log out', ...menu }))
    expect(logout).toHaveBeenCalledTimes(1)
    await waitFor(() => expect(screen.queryByText('demo@example.com')).toBeNull())
    expect(screen.getByRole('button', { name: 'Account menu' })).toHaveTextContent('?')
  })

  it('keeps the shell up when a page crashes, and recovers on navigation', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    stubSession()
    const { user } = renderPage(shell, { route: '/boom' })
    expect(screen.getByRole('heading', { name: 'This page failed to load.' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Reload' })).toBeInTheDocument()
    await user.click(within(rail()).getByRole('link', { name: 'Trade' }))
    expect(await screen.findByText('page body')).toBeInTheDocument()
  })

  it('shows a page skeleton while a route chunk loads', async () => {
    stubSession()
    renderPage(shell, { route: '/slow' })
    expect(screen.getByRole('status', { name: 'Loading page' })).toBeInTheDocument()
    await screen.findByText('$100,194.00')
  })

  it('titles Automations and mounts the notifications bell, its unread count on the button', async () => {
    stubSession()
    vi.spyOn(api, 'notifications').mockResolvedValue({ items: fx.notifications, unread: 2 })
    renderPage(shell, { route: '/automations' })
    expect(within(rail()).getByRole('link', { name: 'Automations' })).toHaveAttribute('aria-current', 'page')
    expect(document.title).toBe('Automations · Foretrade')
    expect(await screen.findByRole('button', { name: 'Notifications, 2 unread' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'All automations', ...menu })).toHaveAttribute('href', '/automations') // the phone's way in
    await screen.findByText('$100,194.00')
  })

  it('offers a skip link to the content', async () => {
    stubSession()
    renderPage(shell, { route: '/' })
    expect(screen.getByRole('link', { name: 'Skip to content' })).toHaveAttribute('href', '#main')
    expect(screen.getByRole('main')).toHaveAttribute('id', 'main')
    await screen.findByText('$100,194.00')
  })
})

describe('PageHeader', () => {
  it('renders the label, serif title, subtitle and actions', () => {
    render(<PageHeader label="Paper trading" title="Paper account" subtitle="Equity and fills." actions={<button>Reset</button>} />)
    expect(screen.getByRole('heading', { level: 1, name: 'Paper account' })).toBeInTheDocument()
    expect(screen.getByText('Paper trading')).toHaveClass('label')
    expect(screen.getByText('Equity and fills.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Reset' })).toBeInTheDocument()
  })

  it('works with a title only', () => {
    render(<PageHeader title="Strategies" />)
    expect(screen.getByRole('heading', { name: 'Strategies' })).toBeInTheDocument()
  })
})
