import type { BoardRow } from '../lib/board'

/** One row of the board with every number known. */
export const boardRow = (over: Partial<BoardRow> = {}): BoardRow => ({
  symbol: 'NVDA', name: 'Nvidia', kind: 'stock', region: 'us', exchange: 'NYSE', venue: 'popdex', contract: 'NVDAUSDT', confirmed: true,
  price: 180, changePct: 1.2, volumeUsd: 2e8, openInterestUsd: 5e7, fundingDayPct: 0.012, fundingYearPct: 4.38, fundingHours: 1, nextFundingAt: null,
  maxLeverage: 20, maxLeverageUsd: 50_000, termsEstimated: false, liquidationPct: 4.2, normalDayPct: 2.1, normalDayOf: 'stock', sessions: 60, sessionsPast: 7,
  basisPct: 0.4, basisDay: '2026-10-12', session: 'closed', changesAt: null, paper: false, real: false, watched: false, why: {}, ...over,
})
