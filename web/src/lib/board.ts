// The board of stock perps (contract "Board"): GET /api/board, and how the page sorts and filters it.
import { get } from './api'
import { instrumentOf } from './binance'

export type BoardRow = {
  symbol: string
  name: string
  kind: 'stock' | 'etf' | 'index'
  region: 'us' | 'asia' | ''
  exchange: string
  venue: 'popdex' | 'binance-futures'
  contract: string
  confirmed: boolean
  price: number | null
  changePct: number | null
  volumeUsd: number | null
  openInterestUsd: number | null
  fundingDayPct: number | null // a long pays when above zero
  fundingYearPct: number | null
  fundingHours: number
  nextFundingAt: string | null
  maxLeverage: number | null
  maxLeverageUsd: number | null
  termsEstimated: boolean
  liquidationPct: number | null // below the entry, for a small long at the most leverage on its own margin
  normalDayPct: number | null
  normalDayOf: 'stock' | 'perp'
  sessions: number
  sessionsPast: number | null // of those, how many fell that far
  basisPct: number | null
  basisDay: string
  session: 'open' | 'closed' | 'unknown'
  changesAt: string | null
  paper: boolean
  real: boolean
  watched: boolean
  why: Partial<Record<WhyField, string>>
}
export type WhyField = 'price' | 'changePct' | 'volumeUsd' | 'openInterestUsd' | 'funding' | 'maxLeverage' | 'liquidationPct' | 'normalDayPct' | 'basisPct' | 'session'
export type Board = {
  rows: BoardRow[]
  venues: { venue: BoardRow['venue']; name: string; ok: boolean; message: string }[]
  at: string
  reading: number // rows whose past days are still to be read
}

export const board = () => get<Board>('/api/board')

export const venueName = (venue: BoardRow['venue']) => (venue === 'popdex' ? 'PopDEX' : 'Binance')

/** How many normal days of the stock liquidation is away at the most leverage; null while either is unknown. */
export const daysAway = (r: BoardRow) => (r.liquidationPct != null && r.normalDayPct ? r.liquidationPct / r.normalDayPct : null)

export const SORTS = [
  { key: 'volume', label: 'Volume', of: (r: BoardRow) => r.volumeUsd },
  { key: 'change', label: '24h change', of: (r: BoardRow) => r.changePct },
  { key: 'interest', label: 'Open interest', of: (r: BoardRow) => r.openInterestUsd },
  { key: 'funding', label: 'Funding', of: (r: BoardRow) => r.fundingDayPct },
  { key: 'leverage', label: 'Max leverage', of: (r: BoardRow) => r.maxLeverage },
  { key: 'room', label: 'Room to liquidation', of: daysAway },
  { key: 'basis', label: 'Gap to last close', of: (r: BoardRow) => r.basisPct },
  { key: 'price', label: 'Price', of: (r: BoardRow) => r.price },
  { key: 'name', label: 'Name', of: (r: BoardRow) => r.symbol },
] as const
export type SortKey = (typeof SORTS)[number]['key']
export type Order = 'high' | 'low'
/** What a first press on a column sorts by: names from A, everything else from the largest. */
export const firstOrder = (key: SortKey): Order => (key === 'name' ? 'low' : 'high')

/** Rows by one column. Unknown stays last in both directions: it is neither small nor large. */
export function sortRows(rows: BoardRow[], key: SortKey, order: Order) {
  const { of } = SORTS.find((s) => s.key === key)!
  const way = order === 'high' ? -1 : 1
  return [...rows].sort((a, b) => {
    const [x, y] = [of(a), of(b)]
    if (x == null || y == null) return x === y ? a.symbol.localeCompare(b.symbol) : x == null ? 1 : -1
    return (typeof x === 'string' ? x.localeCompare(y as string) : x - (y as number)) * way || a.symbol.localeCompare(b.symbol)
  })
}

export type Filter = { q: string; region: 'all' | 'us' | 'asia'; venue: 'all' | BoardRow['venue']; open: boolean; mine: boolean }
export const NO_FILTER: Filter = { q: '', region: 'all', venue: 'all', open: false, mine: false }

export function filterRows(rows: BoardRow[], f: Filter) {
  const words = f.q.trim().toLowerCase().split(/\s+/).filter(Boolean)
  return rows.filter(
    (r) =>
      (f.region === 'all' || r.region === f.region) &&
      (f.venue === 'all' || r.venue === f.venue) &&
      (!f.open || r.session === 'open') &&
      (!f.mine || r.paper || r.real || r.watched) &&
      words.every((w) => `${instrumentOf(r.symbol)} ${r.name} ${venueName(r.venue)}`.toLowerCase().includes(w)),
  )
}

/** "closes in 3 h", "opens in 2 days"; '' when the change isn't known. */
export function untilChange(r: BoardRow, now: number) {
  if (r.session === 'unknown' || !r.changesAt) return ''
  const min = Math.max(Math.round((Date.parse(r.changesAt) - now) / 60_000), 1)
  if (!Number.isFinite(min)) return ''
  const h = Math.round(min / 60)
  const time = min < 60 ? `${min} min` : h < 48 ? `${h} h` : `${Math.round(h / 24)} days`
  return `${r.session === 'open' ? 'closes' : 'opens'} in ${time}`
}
