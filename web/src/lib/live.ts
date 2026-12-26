// Client and types of the user's real trades (contract "My trades").
import { request } from './api'

export type LiveSide = 'long' | 'short'
export type KeyVenue = 'binance' | 'bitget'
export type LiveVenue = 'popdex' | KeyVenue | 'manual' | 'import'

/** The exchanges an account is read from, by name. */
export const EXCHANGES = { popdex: 'PopDEX', binance: 'Binance', bitget: 'Bitget' }
/** Whether the account is read from an exchange, not entered or imported. */
export const isRead = (venue: LiveVenue): venue is 'popdex' | KeyVenue => venue in EXCHANGES
/** Where an account comes from: the exchange's name, or how it got here. */
export const sourceOf = (venue: LiveVenue) => (isRead(venue) ? EXCHANGES[venue] : venue === 'import' ? 'from a file' : 'typed in by you')
export const needsKey = (venue: LiveVenue): venue is KeyVenue => venue === 'binance' || venue === 'bitget'

/** A stop or a target, before fees and slippage. */
export type LiveExit = {
  price: number
  movePct: number | null // from the mark; < 0 = a fall
  change: number | null // equity won or lost from here to there
  pnl: number // the position's result there
  coversPct: number // the part of the position it closes
  pastLiquidation: boolean
}

export type LivePosition = {
  id: string // of one entered by hand, else ''
  accountId: string
  symbol: string
  known: boolean // Foretrade has a page for it
  venueSymbol: string
  side: LiveSide
  qty: number
  entry: number
  mark: number | null
  markSource: string
  stopped: boolean // the mark no longer moves: the market is halted, or its feed is late
  notional: number | null
  leverage: number | null
  marginMode: 'cross' | 'isolated' | ''
  margin: number | null
  unrealizedPnl: number | null
  unrealizedPctMargin: number | null
  unrealizedPctEquity: number | null
  liquidationPrice: number | null
  liquidationMovePct: number | null
  liquidationEstimated: boolean
  liquidationUnknown: '' | 'price' | 'leverage' | 'others' | 'exchange' // what is missing to tell; '' without a price: no price does
  stops: 'set' | 'none' | 'unknown'
  stop: LiveExit | null
  target: LiveExit | null
  fundingPaid: number | null // < 0 = paid
  fundingRatePct: number | null // hourly
  fundingPerDay: number | null // < 0 = pays
  fees: number | null
  openedAt: string | null
  partial: boolean
}

export type LiveAccount = {
  id: string
  venue: LiveVenue
  label: string
  address: string
  createdAt: string
  estimated: boolean
  key: { hint: string; ipBound: boolean | null; checkedAt: string } | null // the stored key that can only read
  syncedAt: string | null
  problem: '' | 'unreachable' | 'no_account' | 'restricted' | 'key_refused' | 'key_rights' | 'key_unclear' | 'key_unreadable'
  balance: number | null
  balanceAt: string | null
  equity: number | null
  freeMargin: number | null
  marginRatioPct: number | null
  notional: number
  effectiveLeverage: number | null
  unrealizedPnl: number | null
  fundingPerDay: number | null
  positions: LivePosition[]
  history: { fills: number; first: string | null; last: string | null; complete: boolean; limited: boolean }
}

export type LiveSnapshot = { at: string; accounts: LiveAccount[] }

export type LiveFill = {
  accountId: string
  id: string
  symbol: string
  venueSymbol: string
  side: 'buy' | 'sell'
  positionSide: LiveSide | ''
  qty: number
  price: number
  fee: number
  feeAsset: string
  realizedPnl: number | null
  orderId: string
  maker: boolean | null
  cause: '' | 'liquidation' | 'adl' | 'stop' | 'delisting'
  at: string
}

export type LivePositionInput = {
  accountId?: string
  symbol: string
  side: LiveSide
  qty: number
  entry: number
  leverage: number
  stop: number | null
  target: number | null
  fees: number
  openedAt?: string
}

export type LiveImportInput = { csv: string; accountId?: string; label?: string; utcOffset: number }

export type LiveImportPreview = {
  rows: number
  fills: number
  known: number // stored already
  errorCount: number
  errors: { row: number; message: string }[]
  timeZone: string // stated by the file, '' = not
  first: string | null
  last: string | null
  symbols: { venueSymbol: string; symbol: string; fills: number }[]
  sample: LiveFill[]
  open: LivePosition[]
}

export type LiveKeyInput = { key: string; secret: string; passphrase?: string }

type One = { account: LiveAccount }
const at = (id: string) => encodeURIComponent(id)

export const live = {
  snapshot: () => request<LiveSnapshot>('GET', '/api/live'),
  fills: (account = '', limit = 50) => request<{ fills: LiveFill[] }>('GET', `/api/live/fills?account=${at(account)}&limit=${limit}`),
  add: (body: { venue: LiveVenue; address?: string; label?: string; balance?: number } & Partial<LiveKeyInput>) =>
    request<One & { subaccounts: string[] }>('POST', '/api/live/accounts', body),
  update: (id: string, body: { label?: string; balance?: number | null }) => request<One>('PATCH', `/api/live/accounts/${at(id)}`, body),
  remove: (id: string) => request<void>('DELETE', `/api/live/accounts/${at(id)}`),
  replaceKey: (id: string, body: LiveKeyInput) => request<One>('PUT', `/api/live/accounts/${at(id)}/key`, body),
  open: (body: LivePositionInput) => request<One & { positionId: string }>('POST', '/api/live/positions', body),
  edit: (id: string, body: LivePositionInput) => request<One>('PUT', `/api/live/positions/${at(id)}`, body),
  close: (id: string, body: { price: number; qty?: number; fee?: number; at?: string }) =>
    request<One & { realizedPnl: number }>('POST', `/api/live/positions/${at(id)}/close`, body),
  forget: (id: string) => request<void>('DELETE', `/api/live/positions/${at(id)}`),
  preview: (body: LiveImportInput) => request<LiveImportPreview>('POST', '/api/live/import/preview', body),
  import: (body: LiveImportInput) => request<One & { added: number; known: number; skipped: number }>('POST', '/api/live/import', body),
}

export const SECRET_REFUSAL =
  'That looks like a private key, an API secret or a seed phrase. It was not sent and not saved. Nothing like that belongs in this field. ' +
  'If you have shared that key anywhere, treat it as exposed and move your funds to a new wallet.'

/** The server's own check (accounts.go secretLike), done before anything leaves the browser. */
export function secretLike(text: string) {
  if (/[0-9A-Za-z]{48,}/.test(text)) return true
  return isPhrase(text)
}

/** What must not be entered even where an exchange's API key belongs: a wallet's private key or seed phrase. */
export const walletSecret = (text: string) => /^\s*0x[0-9a-f]{64}\s*$/i.test(text) || isPhrase(text)

function isPhrase(text: string) {
  const words = text.split(/[^\p{L}\p{M}]+/u).filter((w) => {
    const n = [...w].length
    return n > 0 && n <= 10 && (n >= 3 || !/^[\0-\x7f]*$/.test(w))
  })
  return words.length >= 11
}

/** "0x1234…5678" */
export const shortAddress = (address: string) => (address.length > 12 ? `${address.slice(0, 6)}…${address.slice(-4)}` : address)
