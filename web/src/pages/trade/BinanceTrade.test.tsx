// The Trade page for the stocks Binance's futures price, and the choice between two exchanges for one stock.
import { screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../lib/api'
import type { VenueStatus } from '../../lib/binance'
import type { Asset, Instrument } from '../../lib/types'
import * as fx from '../../test/fixtures'
import { currentPath, FakeWebSocket, renderPage, stubSession } from '../../test/utils'
import { TradePage } from './TradePage'

const home = fx.universeAssets.find((a) => a.symbol === 'NVDA')!
const perp = (symbol: string, name: string, price: number): Asset => ({
  ...home, symbol, name, price, pair: `binance-futures:${symbol.split('@')[0]}USDT`, venue: 'binance-futures', underlying: `NYSE: ${symbol.split('@')[0]}`, range24hSource: 'ticker',
})
const ko = perp('KO', 'Coca-Cola', 71.2)
const nvda = perp('NVDA@BINANCE', 'NVIDIA', 201)
const row: Instrument = { ...fx.instruments[0], symbol: 'KO', pair: ko.pair, name: ko.name, class: 'stock', venue: 'binance-futures', region: 'us', sessionVenue: 'NYSE', localCurrency: 'USD', underlying: ko.underlying!, yahoo: 'KO', listed: true, index: null }
const status = (over: Partial<VenueStatus> = {}): { venues: VenueStatus[] } => ({
  venues: [{ venue: 'binance-futures', name: 'Binance', state: 'ok', message: '', since: null, retryAt: null, only: 1, also: [{ of: 'NVDA', symbol: 'NVDA@BINANCE', contract: 'NVDAUSDT' }], ...over }],
})
const open = (symbol: string) => renderPage(<TradePage />, { route: `/trade/${symbol}`, path: '/trade/:symbol' })
const refused = "Binance doesn't serve this server's location."

beforeEach(() => {
  stubSession({ listed: true })
  const extra = [ko, nvda]
  vi.mocked(api.instruments).mockResolvedValue({ instruments: [...fx.instruments, row], etag: null })
  vi.mocked(api.assets).mockImplementation(async (scope, asked) => ({
    assets: scope === 'listed' ? [...fx.listedAssets, ko] : [...fx.assets, home, ...extra.filter((a) => asked?.includes(a.symbol))],
  }))
  vi.spyOn(api, 'priceVenues').mockResolvedValue(status())
  vi.spyOn(api, 'candles').mockResolvedValue({ candles: [{ t: 1_791_000_000, o: 70, h: 72, l: 69, c: 71, v: 1000 }] })
  vi.spyOn(api, 'trades').mockResolvedValue({ trades: [] })
  vi.spyOn(api, 'derivatives').mockResolvedValue({ derivatives: null })
})

describe('Trade page · Binance stock perps', () => {
  it('shows a stock only Binance prices as its perp, charted from the API and not from the coin stream', async () => {
    open('KO')
    expect(await screen.findByRole('heading', { level: 1, name: 'Coca-Cola' })).toBeInTheDocument()
    expect(screen.getByText('KO · Binance perp')).toBeInTheDocument()
    expect(await screen.findByTitle(/^Binance perp mark used for paper fills/)).toHaveTextContent('$71.20')
    await waitFor(() => expect(vi.mocked(api.candles).mock.calls.map((c) => c[0])).toContain('KO'))
    expect(FakeWebSocket.instances.filter((w) => /kousdt/i.test(w.url))).toHaveLength(0)
    expect(screen.queryByRole('navigation', { name: 'Exchange that prices it' })).toBeNull() // only one prices it
  })

  it('offers both exchanges for a stock that has two, each its own instrument', async () => {
    const { user } = open('NVDA')
    const pick = await screen.findByRole('navigation', { name: 'Exchange that prices it' })
    expect(within(pick).getByRole('link', { name: 'Hyperliquid' })).toHaveAttribute('aria-current', 'page')
    await user.click(within(pick).getByRole('link', { name: 'Binance' }))
    expect(currentPath()).toBe('/trade/NVDA@BINANCE')
    expect(await screen.findByText('NVDA@BINANCE · Binance perp')).toBeInTheDocument()
    expect(await screen.findByTitle(/^Binance perp mark/)).toHaveTextContent('$201.00')
    expect(within(screen.getByRole('navigation', { name: 'Exchange that prices it' })).getByRole('link', { name: 'Binance' })).toHaveAttribute('aria-current', 'page')
  })

  it('falls back to the stock itself when the other exchange has no such contract', async () => {
    vi.mocked(api.assets).mockImplementation(async (scope) => ({ assets: scope === 'listed' ? fx.listedAssets : [...fx.assets, home] }))
    open('NVDA@BINANCE')
    await waitFor(() => expect(currentPath()).toBe('/trade/NVDA'))
  })

  it('says once that Binance turns this server away, and where the price comes from', async () => {
    vi.mocked(api.priceVenues).mockResolvedValue(status({ state: 'restricted', message: refused, only: 0, also: [] }))
    open('NVDA')
    expect(await screen.findByText(`${refused} NVDA is priced at Hyperliquid.`)).toBeInTheDocument()
    expect(screen.getAllByText(new RegExp(refused))).toHaveLength(1)
  })

  it('says nothing of Binance when the operator turned it off, on a coin, or while it cannot be told', async () => {
    vi.mocked(api.priceVenues).mockResolvedValue(status({ state: 'off', message: 'Turned off.', only: 0, also: [] }))
    const { unmount } = open('NVDA')
    await screen.findByText('NVDA · Hyperliquid perp')
    await waitFor(() => expect(api.priceVenues).toHaveBeenCalled())
    expect(screen.queryByText(/Turned off/)).toBeNull()
    unmount()
    vi.mocked(api.priceVenues).mockClear()
    open('SOL')
    await screen.findByRole('heading', { level: 1 })
    expect(api.priceVenues).not.toHaveBeenCalled()
  })
})
