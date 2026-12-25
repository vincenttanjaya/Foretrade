// Watchlists for the component tests and the e2e mock (contract "Watchlists").
import type { Watchlist, WatchRow } from '../lib/watch'

const base = { note: '', target: null, currency: 'USD', known: true, freshness: '', highSince: null, targetPct: null } as const
const wave = (from: number, to: number) => Array.from({ length: 31 }, (_, i) => from + ((to - from) * i) / 30 + Math.sin(i / 2) * (Math.abs(to - from) / 6))

/** What the server measures for each market the fixtures know. */
export const watchRows: Record<string, WatchRow> = {
  NVDA: { ...base, symbol: 'NVDA', name: 'NVIDIA', note: 'Wait for the earnings call', target: 150, price: 174.8, change24hPct: -1.24, change7dPct: -3.1, fromHighPct: -18.2, spark: wave(190, 174.8), targetPct: -14.19 },
  '6501.T': { ...base, symbol: '6501.T', name: 'Hitachi', currency: 'JPY', price: 4850, freshness: 'delayed', change24hPct: 0.62, change7dPct: 2.4, fromHighPct: -7.4, spark: wave(4600, 4850) },
  BTC: { ...base, symbol: 'BTC', name: 'Bitcoin', price: 97_250.5, change24hPct: 2.05, change7dPct: 4.8, fromHighPct: 0, spark: wave(90_000, 97_250) },
  SMSN: { ...base, symbol: 'SMSN', name: 'Samsung Electronics', price: 62.5, change24hPct: 0, change7dPct: null, fromHighPct: -9.2, highSince: '2026-06-01', spark: wave(68, 62.5) },
}

export const watchItem = (symbol: string) => {
  const { name, note, target, currency } = watchRows[symbol] ?? { ...base, name: symbol }
  return { symbol, name, note, target, currency }
}

export const watchlists = (): Watchlist[] => [
  { id: 'w1', name: 'Watchlist', items: ['NVDA', '6501.T', 'BTC'].map(watchItem) },
  { id: 'w2', name: 'Asia chips', items: ['SMSN'].map(watchItem) },
]
