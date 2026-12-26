// What the exchanges changed (docs/API-CONTRACT.md "What changed on the exchanges"): the types, the client and their words.
import { get } from './api'
import { fmtDate } from './format'
import type { PerpTerms } from './types'

export type ExchangeTerms = {
  venue: string
  asOf: string // YYYY-MM-DD, when its margin terms were last seen
  read: boolean // from the exchange, not written down by hand
  old: boolean
  says: string
  watch: boolean // a change of the margin terms is noticed
}
export type ExchangeChange = {
  id: string
  venue: string
  contract: string
  symbol: string // '' when Foretrade has no page for it
  kind: 'terms' | 'listed' | 'delisted' | 'halted' | 'resumed'
  direction: 'tighter' | 'looser' | ''
  says: string[]
  from: string // the old state was last seen then
  at: string // the new one was first seen then
  mine: boolean
}

export const exchangeChanges = (signal?: AbortSignal) => get<{ exchanges: ExchangeTerms[]; changes: ExchangeChange[] }>('/api/market/terms-changes', signal)

/** "Between Jan 5, 2027 and Jan 6, 2027": all that two reads a day apart can tell. */
export function changedWhen(c: ExchangeChange): string {
  const from = fmtDate(c.from), at = fmtDate(c.at)
  return from === at ? `On ${at}` : `Between ${from} and ${at}`
}

/** Whose terms, and of which day: "PopDEX terms of Dec 24, 2026". Every place that shows a cap says it. */
export function termsOf(t: PerpTerms): string {
  if (!t.asOf) return ''
  return `${t.venue ?? 'PopDEX'} terms of ${fmtDate(t.asOf)}`
}

/** What a contract PopDEX stopped trading means for an order here; null while it trades. */
export function stoppedText(t: PerpTerms): string | null {
  if (t.status === 'halted') return `PopDEX takes no orders in ${t.contract} for now. This paper order still fills here.`
  if (t.status === 'delisted') return `PopDEX no longer lists ${t.contract}. This paper order still fills here, on the last terms it had.`
  return null
}
