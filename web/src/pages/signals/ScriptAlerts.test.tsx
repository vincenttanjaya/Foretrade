import { screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { api, ApiError } from '../../lib/api'
import type { ScriptAlerts, ScriptAlertServer } from '../../lib/types'
import * as fx from '../../test/fixtures'
import { currentPath, renderPage, stubSession } from '../../test/utils'
import { OPENMARKET_MESSAGE_LIMIT, reachProblem, readable, signalFacts, signalTitle, template, ticketSide } from './scriptSignals'
import { SignalsPage } from './SignalsPage'

const URL_ONCE = 'https://trade.example.com/api/hooks/alerts/fth_secret'
function open(data: Partial<ScriptAlerts> = {}, portfolio = fx.portfolio) {
  stubSession({ portfolio })
  const read = vi.spyOn(api, 'scriptAlerts').mockResolvedValue(fx.scriptAlerts(data))
  return { read, ...renderPage(<SignalsPage />, { route: '/signals?tab=alerts', path: '/signals' }) }
}
const message = () => screen.getByLabelText<HTMLTextAreaElement>('Message to paste')
const pick = (group: string, name: string) => within(screen.getByRole('group', { name: group })).getByRole('button', { name })

describe('script alert messages', () => {
  it('are JSON for every sender and action, short enough for a script on OpenMarket', () => {
    for (const action of ['buy', 'sell', 'close'] as const) {
      expect(JSON.parse(template('openmarket', action))).toEqual({ symbol: '{{symbol}}', action, price: '{{close}}' })
      expect(template('openmarket', action).length).toBeLessThan(OPENMARKET_MESSAGE_LIMIT)
      expect(JSON.parse(template('tradingview', action))).toMatchObject({ symbol: '{{ticker}}', exchange: '{{exchange}}', action })
    }
    expect(JSON.parse(template('tradingview', 'strategy'))).toMatchObject({ action: '{{strategy.order.action}}' })
  })

  it('say what keeps each sender from reaching this server', () => {
    const at = (over: Partial<ScriptAlertServer>): ScriptAlertServer => ({ origin: 'https://x.example', problem: '', https: true, ...over })
    expect(reachProblem(at({}), 'openmarket')).toBe('')
    expect(reachProblem(at({}), 'tradingview')).toBe('')
    for (const sender of ['openmarket', 'tradingview'] as const) {
      const name = sender === 'openmarket' ? 'OpenMarket' : 'TradingView'
      expect(reachProblem(at({ origin: 'http://localhost:8080', problem: 'local', https: false }), sender)).toMatch(`${name} can't reach http://localhost:8080: that address works only on the computer`)
      expect(reachProblem(at({ problem: 'private' }), sender)).toMatch('only inside your own network')
      expect(reachProblem(at({ origin: '', problem: 'unset' }), sender)).toMatch(/doesn't know its own public address.*APP_URL/)
    }
    expect(reachProblem(at({ problem: 'port' }), 'tradingview')).toMatch('only to ports 80 and 443')
    expect(reachProblem(at({ problem: 'port' }), 'openmarket')).toBe('') // nothing known about its ports
    expect(reachProblem(at({ problem: 'ipv6' }), 'tradingview')).toMatch('IPv6')
    expect(reachProblem(at({ https: false }), 'openmarket')).toMatch('only to https:// addresses')
    // Plain http on port 80 does reach TradingView, so this one is only a warning.
    expect(reachProblem(at({ https: false }), 'tradingview')).toMatch(/isn't https.*behind https if you can\.$/)
  })

  it('read as a title, its facts and the side a ticket opens on', () => {
    expect(signalTitle(fx.scriptSignal())).toBe('Buy NVDA')
    expect(signalTitle(fx.scriptSignal({ status: 'unknown_symbol', symbol: null, ticker: 'NYSE:GME', action: 'sell' }))).toBe('Sell NYSE:GME')
    expect(signalTitle(fx.scriptSignal({ status: 'not_understood', symbol: null, action: 'buy' }))).toBe('Not understood')
    expect(signalFacts(fx.scriptSignal())).toBe('Price 180.5 · interval 60 · sent as NVDAUSDT')
    expect(signalFacts(fx.scriptSignal({ ticker: 'NVDA', price: null, interval: '' }))).toBe('')
    expect(signalFacts(fx.scriptSignal({ ticker: 'NVDA', price: 0.00001234, interval: '' }))).toBe('Price 0.00001234')
    expect([ticketSide('buy', -1), ticketSide('sell', 0), ticketSide('close', 2), ticketSide('close', -2), ticketSide('close', 0), ticketSide(null, 1)])
      .toEqual(['buy', 'sell', 'sell', 'buy', null, null])
    expect(readable('{"a":{"b":1}}')).toBe('{\n  "a": {\n    "b": 1\n  }\n}')
    expect([readable('Buy NVDA'), readable('"x"'), readable('{"a":')]).toEqual(['Buy NVDA', '"x"', '{"a":'])
  })
})

describe('Script alerts', () => {
  it('is a view of the Signals page, kept in the address bar', async () => {
    vi.spyOn(api, 'signals').mockReturnValue(new Promise(() => {}))
    stubSession()
    vi.spyOn(api, 'scriptAlerts').mockResolvedValue(fx.scriptAlerts())
    const { user } = renderPage(<SignalsPage />, { route: '/signals', path: '/signals' })
    expect(pick('Signals view', 'Momentum screen')).toHaveAttribute('aria-pressed', 'true')
    await user.click(pick('Signals view', 'Script alerts'))
    expect(currentPath()).toBe('/signals?tab=alerts')
    expect(await screen.findByRole('article', { name: 'Buy NVDA' })).toBeInTheDocument()
    await user.click(pick('Signals view', 'Momentum screen'))
    expect(currentPath()).toBe('/signals')
  })

  it('makes an address, shows it once, copies it, and tests the message', async () => {
    const { user, read } = open({ address: null, signals: [] })
    vi.spyOn(api, 'createScriptAddress').mockResolvedValue({ url: URL_ONCE, address: { createdAt: '2026-10-20T10:00:00Z', notify: true } })
    expect(await screen.findByText('Create your address first. Signals sent to it appear here.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Send a test' })).toBeDisabled()

    await user.click(screen.getByRole('button', { name: 'Create my address' }))
    const field = await screen.findByLabelText('Address to paste')
    expect(field).toHaveValue(URL_ONCE)
    expect(field).toHaveFocus()
    expect(field).toHaveAccessibleDescription(/shown only this once/)
    await user.click(screen.getByRole('button', { name: 'Copy address' }))
    expect(await navigator.clipboard.readText()).toBe(URL_ONCE)
    await user.click(screen.getByRole('button', { name: 'Copy message' }))
    expect(await navigator.clipboard.readText()).toBe(template('openmarket', 'buy'))

    const tested = fx.scriptSignal({ id: 'sa-2', test: true, ticker: 'NVDA/USD' })
    const test = vi.spyOn(api, 'testScriptAlert').mockResolvedValue({ signal: tested })
    read.mockResolvedValue(fx.scriptAlerts({ signals: [tested] }))
    await user.click(screen.getByRole('button', { name: 'Send a test' }))
    expect(test).toHaveBeenCalledExactlyOnceWith(template('openmarket', 'buy'))
    expect(await screen.findByText('Read as: Buy NVDA.')).toBeInTheDocument()
    expect(await screen.findByRole('article', { name: 'Buy NVDA, test' })).toHaveTextContent('Test')
  })

  it('offers OpenMarket first, then TradingView, each with its own message and steps', async () => {
    const { user } = open()
    await screen.findByRole('article', { name: 'Buy NVDA' })
    expect(within(screen.getByRole('group', { name: 'Where your script runs' })).getAllByRole('button').map((b) => b.textContent)).toEqual(['OpenMarket', 'TradingView'])
    expect(message()).toHaveValue(template('openmarket', 'buy'))
    await user.click(pick('What the alert says', 'Close'))
    expect(message()).toHaveValue(template('openmarket', 'close'))
    expect(screen.getByText(/Send one real alert and check that it arrives here/)).toBeInTheDocument()
    expect(screen.getByText(/that your plan can send script alerts to a webhook/)).toBeInTheDocument()
    expect(within(screen.getByRole('group', { name: 'What the alert says' })).queryByRole('button', { name: 'Strategy' })).toBeNull()

    await user.click(pick('Where your script runs', 'TradingView'))
    expect(message()).toHaveValue(template('tradingview', 'buy'))
    await user.click(pick('What the alert says', 'Strategy'))
    expect(message()).toHaveValue(template('tradingview', 'strategy'))
    expect(screen.getByText(/two-factor authentication/)).toBeInTheDocument()

    // OpenMarket's cap on a script's message.
    await user.click(pick('Where your script runs', 'OpenMarket'))
    await user.click(message())
    await user.paste('x'.repeat(200))
    expect(message()).toHaveAccessibleDescription(/OpenMarket allows 200/)
  })

  it('says plainly when nothing can reach this server', async () => {
    open({ server: { origin: 'http://localhost:8080', problem: 'local', https: false } })
    expect(await screen.findByRole('note')).toHaveTextContent(
      'OpenMarket can\'t reach http://localhost:8080: that address works only on the computer Foretrade runs on. Give Foretrade a public https:// address, such as a domain name or a tunnel to this computer, and set APP_URL to it. Until then, only "Send a test" works.',
    )
  })

  it('opens a ticket for a buy, a sell, and a close of the position held', async () => {
    const held = fx.portfolio.positions[0]
    open({
      signals: [
        fx.scriptSignal({ id: '1' }),
        fx.scriptSignal({ id: '2', symbol: '6501.T', ticker: 'TSE:6501', action: 'sell' }),
        fx.scriptSignal({ id: '3', symbol: held.symbol, ticker: held.symbol, action: 'close' }),
        fx.scriptSignal({ id: '4', symbol: 'TSLA', ticker: 'TSLA', action: 'close' }),
      ],
    })
    const link = (name: string) => within(screen.getByRole('article', { name })).queryByRole('link', { name: 'Open ticket' })
    await screen.findByRole('article', { name: 'Buy NVDA' })
    expect(link('Buy NVDA')).toHaveAttribute('href', '/trade/NVDA?side=buy')
    expect(link('Sell 6501.T')).toHaveAttribute('href', '/trade/6501.T?side=sell')
    await waitFor(() => expect(link(`Close ${held.symbol}`)).toHaveAttribute('href', `/trade/${held.symbol}?side=${held.qty > 0 ? 'sell' : 'buy'}`))
    expect(link('Close TSLA')).toBeNull()
    expect(screen.getByRole('article', { name: 'Close TSLA' })).toHaveTextContent('You hold no TSLA to close.')
  })

  it('shows what could not be read as text, with the reason and a copy of it', async () => {
    const raw = '{"event":"fired","note":"<img src=x onerror=alert(1)>"}'
    const { user, container } = open({
      signals: [
        fx.scriptSignal({ id: '1', status: 'not_understood', symbol: null, ticker: '', action: null, price: null, interval: '', raw, reason: 'No signal found in this JSON.' }),
        fx.scriptSignal({ id: '2', status: 'unknown_symbol', symbol: null, ticker: 'NYSE:GME', note: '<b>bold</b>', count: 3 }),
      ],
    })
    const lost = await screen.findByRole('article', { name: 'Not understood' })
    expect(lost).toHaveTextContent('No signal found in this JSON.')
    expect(within(lost).getByRole('region', { name: 'Message as received' }).textContent).toBe('{\n  "event": "fired",\n  "note": "<img src=x onerror=alert(1)>"\n}')
    await user.click(within(lost).getByRole('button', { name: 'Copy text' }))
    expect(await navigator.clipboard.readText()).toBe(raw) // as it came
    const unknown = screen.getByRole('article', { name: 'Buy NYSE:GME' })
    expect(unknown).toHaveTextContent('Not in Foretrade')
    expect(unknown).toHaveTextContent('3 times')
    expect(unknown).toHaveTextContent('<b>bold</b>')
    expect(within(unknown).queryByRole('link')).toBeNull()
    expect(container.querySelector('article img[src="x"], article b')).toBeNull()
  })

  it('replaces and deletes the address only after a confirmation, and keeps a refused one open', async () => {
    const { user } = open()
    const create = vi.spyOn(api, 'createScriptAddress').mockRejectedValueOnce(new ApiError(500, 'internal', 'Something went wrong.'))
      .mockResolvedValue({ url: URL_ONCE, address: { createdAt: '2026-10-20T10:00:00Z', notify: false } })
    const remove = vi.spyOn(api, 'deleteScriptAddress').mockResolvedValue(undefined)
    await user.click(await screen.findByRole('button', { name: 'Replace address' }))
    const dialog = screen.getByRole('dialog', { name: 'Replace your address?' })
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    expect(create).not.toHaveBeenCalled()

    await user.click(screen.getByRole('button', { name: 'Replace address' }))
    const again = screen.getByRole('dialog', { name: 'Replace your address?' })
    await user.click(within(again).getByRole('button', { name: 'Replace address' }))
    expect(await within(again).findByRole('alert')).toHaveTextContent('Something went wrong.')
    await user.click(within(again).getByRole('button', { name: 'Replace address' }))
    expect(await screen.findByLabelText('Address to paste')).toHaveValue(URL_ONCE)
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(screen.getByLabelText('Address to paste')).toHaveFocus()
    expect(screen.getByRole('checkbox', { name: 'Notify me about signals' })).not.toBeChecked()

    await user.click(screen.getByRole('button', { name: 'Delete address' }))
    await user.click(within(screen.getByRole('dialog', { name: 'Delete your address?' })).getByRole('button', { name: 'Delete address' }))
    expect(remove).toHaveBeenCalledOnce()
    expect(await screen.findByRole('button', { name: 'Create my address' })).toBeInTheDocument()
    expect(screen.queryByLabelText('Address to paste')).toBeNull()
    expect(screen.getByRole('article', { name: 'Buy NVDA' })).toBeInTheDocument() // received signals stay
  })

  it('turns notifications off, and says when that failed', async () => {
    const { user } = open()
    const update = vi.spyOn(api, 'updateScriptAddress').mockResolvedValueOnce({ address: { createdAt: '2026-10-19T08:00:00Z', notify: false } })
      .mockRejectedValue(new ApiError(500, 'internal', 'Something went wrong.'))
    const box = await screen.findByRole('checkbox', { name: 'Notify me about signals' })
    await user.click(box)
    expect(update).toHaveBeenLastCalledWith(false)
    await waitFor(() => expect(box).not.toBeChecked())
    await user.click(box)
    expect(await screen.findByRole('alert')).toHaveTextContent('Something went wrong.')
    expect(box).not.toBeChecked()
  })

  it('shows a load error with a retry, and older signals on request', async () => {
    stubSession()
    const full = Array.from({ length: 100 }, (_, i) => fx.scriptSignal({ id: `s${i}` }))
    const read = vi.spyOn(api, 'scriptAlerts').mockRejectedValueOnce(new ApiError(500, 'internal', 'Down.')).mockResolvedValue(fx.scriptAlerts({ signals: full }))
    const { user } = renderPage(<SignalsPage />, { route: '/signals?tab=alerts', path: '/signals' })
    expect(await screen.findByText("Couldn't load your script alerts.")).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    await user.click(await screen.findByRole('button', { name: 'Show older signals' }))
    await waitFor(() => expect(read).toHaveBeenLastCalledWith(500))
    expect(screen.queryByRole('button', { name: 'Show older signals' })).toBeNull()
  })
})
