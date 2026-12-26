// Client, types and shared state of the watchlists (contract "Watchlists").
import { createContext, use } from 'react'
import { get, request } from './api'
import { fmtPct } from './format'

export type WatchItem = { symbol: string; name: string; note: string; target: number | null; currency: string }
/** How a market stood on a list when a change to it was drafted: the API refuses the change once that is no longer so. */
export type WatchSeen = { listed: boolean; note: string; target: number | null }
export type Watchlist = { id: string; name: string; items: WatchItem[] }
export type WatchRow = WatchItem & {
  known: boolean
  price: number | null
  freshness: '' | 'delayed' | 'old'
  change24hPct: number | null
  change7dPct: number | null
  fromHighPct: number | null // ≤ 0
  highSince: string | null
  spark: number[]
  targetPct: number | null
}

const list = (id: string) => `/api/watchlists/${encodeURIComponent(id)}`
const item = (id: string, symbol: string) => `${list(id)}/items/${encodeURIComponent(symbol)}`
const one = (r: { list: Watchlist }) => r.list

/** The first list, made when there is none. */
export const FIRST = 'default'

export const watch = {
  lists: () => get<{ lists: Watchlist[] }>('/api/watchlists').then((r) => r.lists),
  rows: (id: string) => get<{ rows: WatchRow[]; more: boolean }>(`${list(id)}/rows`),
  create: (name: string) => request<{ list: Watchlist }>('POST', '/api/watchlists', { name }).then(one),
  edit: (id: string, change: { name?: string; order?: string[] }) => request<{ list: Watchlist }>('PATCH', list(id), change).then(one),
  drop: (id: string) => request<void>('DELETE', list(id)),
  put: (id: string, symbol: string, change: { note?: string; target?: number | null; expect?: WatchSeen } = {}) => request<{ list: Watchlist }>('PUT', item(id, symbol), change).then(one),
  remove: (id: string, symbol: string) => request<{ list: Watchlist }>('DELETE', item(id, symbol)).then(one),
}

/** What a page inside a WatchProvider shares: the lists, and what can be done with them. */
export type Watching = {
  lists: Watchlist[] | null // null: not read (yet)
  add: (symbol: string) => Promise<void>
  edit: (symbol: string) => void // opens the dialog
  took: (list: Watchlist) => void // a change the server answered with
  gone: (id: string) => void
  reload: () => Promise<void>
}

export const WatchContext = createContext<Watching | null>(null)
export const useWatch = () => use(WatchContext)

/** "18% below its 52-week high", "at its 52-week high", "9% below its high since Jun 1". */
export function fromHigh(pct: number, since: string | null) {
  const high = since ? `high since ${new Date(since).toLocaleDateString('en-US', { month: 'short', day: 'numeric', timeZone: 'UTC' })}` : '52-week high'
  return pct > -0.05 ? `at its ${high}` : `${away(pct)} below its ${high}`
}

/** The size of a move: "0.4%", "18%". */
export const away = (pct: number) => fmtPct(Math.abs(pct), { decimals: Math.abs(pct) < 9.95 ? 1 : 0 })

/** What `symbols` in the order of the list look like with `symbol` one place up (-1) or down (1). */
export function moved(symbols: string[], symbol: string, by: -1 | 1) {
  const from = symbols.indexOf(symbol)
  const to = from + by
  if (from < 0 || to < 0 || to >= symbols.length) return symbols
  const next = [...symbols]
  ;[next[from], next[to]] = [next[to], next[from]]
  return next
}
