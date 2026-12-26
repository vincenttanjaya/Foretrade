// "What changed on the exchanges" for the mock API: one quiet server, and with `changed` a week of changes for its spec.
import type { ExchangeChange, ExchangeTerms } from '../src/lib/exchanges'

type On = (method: string, path: string, handler: () => unknown) => unknown

const popdex: ExchangeTerms = { venue: 'PopDEX', asOf: '2026-12-24', read: true, old: false, watch: true, says: 'Margin terms last read on Dec 24, 2026.' }

export function registerExchanges(on: On) {
  on('GET', '/api/market/terms-changes', () => ({ exchanges: [popdex], changes: [] }))
}

const change = (id: string, over: Partial<ExchangeChange>): ExchangeChange => ({
  id, venue: 'PopDEX', contract: `${over.symbol}USDT`, symbol: '', kind: 'terms', direction: '', says: [], from: '2027-01-05T09:00:00Z', at: '2027-01-06T09:10:00Z', mine: false, ...over,
})
export const changed: { exchanges: ExchangeTerms[]; changes: ExchangeChange[] } = {
  exchanges: [
    { ...popdex, asOf: '2027-01-03', old: true, says: 'Margin terms are those of Jan 3, 2027. PopDEX could not be read since, so a change after that day is not known here.' },
    { venue: 'Binance', asOf: '2026-11-30', read: false, old: true, watch: false, says: 'Margin terms are those a public project recorded on Nov 30, 2026. Binance shows them only to its own customers, so a change after that day is not known here. New, halted and dropped contracts are noticed.' },
  ],
  changes: [
    change('1', { symbol: 'NVDA', direction: 'tighter', mine: true, says: ['Maximum leverage 20× → 10×', 'Maintenance margin 3% → 5% on the first $200K', '10× now up to $200K, was $500K', '5× now up to $500K, was $1M', 'And 3 more changes to its steps'] }),
    change('2', { symbol: 'TSLA', kind: 'halted', says: ['PopDEX takes no orders in it for now'] }),
    change('3', { symbol: 'AAPL', direction: 'looser', says: ['20× now up to $300K, was $200K'] }),
    change('4', { symbol: '', contract: '1000PEPEUSDT', venue: 'Binance', kind: 'delisted', says: ['Binance no longer lists it'] }),
    change('5', { symbol: 'AVGO', kind: 'listed', says: ['New on PopDEX, up to 20×'] }),
    change('6', { symbol: 'GOOGL', kind: 'resumed', says: ['It trades again on PopDEX'] }),
    change('7', { symbol: 'QQQ', says: ['Highest funding 2.25% → 3% per 8 hours'] }),
  ],
}
