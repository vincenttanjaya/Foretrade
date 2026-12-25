// Binance's stock perps (contract "Binance stock perps"): a second place to price a stock, where Binance serves the server.
// No imports beyond types: the mock API runs it under Node.
import type { Asset } from './types'

export type VenueStatus = {
  venue: 'binance-futures'
  name: string
  state: 'unread' | 'ok' | 'restricted' | 'refused' | 'limited' | 'down' | 'off'
  message: string // a sentence to show, '' when there is nothing to say
  since: string | null
  retryAt: string | null
  only: number // stocks and funds priced nowhere else here
  also: { of: string; symbol: string; contract: string }[] // {of: 'NVDA', symbol: 'NVDA@BINANCE'}
}

/** Another exchange's perp on an instrument that has one here: "NVDA@BINANCE". It is an instrument of its own. */
export const isAlternative = (symbol: string) => symbol.endsWith('@BINANCE')
/** "NVDA@BINANCE" → "NVDA"; every other symbol as it is. */
export const instrumentOf = (symbol: string) => symbol.split('@')[0]
/** Whether Binance's futures mark prices it; `venue` is the asset's or the catalogue row's, when there is one. */
export const onBinance = (symbol: string, venue?: Asset['venue']) => venue === 'binance-futures' || isAlternative(symbol)
/** Binance's taker fee on a perp account, for copy; the ticket's figures use PerpTerms.feeRate. */
export const BINANCE_FEE = 0.0005
