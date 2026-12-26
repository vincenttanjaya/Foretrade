// "My reasons" (docs/API-CONTRACT.md "My reasons"): why the user holds or wants a market, kept with the figures of that
// day and held against today's. Every state and sentence comes from the server's rules; the page only lays them out.
import { get, qs, request } from './api'
import type { Credits } from './types'
import type { PartSum } from './value'

export type ReasonState = 'true' | 'weakening' | 'broken' | 'unknown'
export type ReasonSide = 'long' | 'short'
export type ReasonOrigin = 'idea' | 'paper' | 'real' | 'free'
export type ReasonOutcome = 'right' | 'partly' | 'wrong' | 'unclear'
export type ConditionKind = 'price_below' | 'price_above' | 'earnings_fall' | 'margin_fall' | 'debt_rise' | 'warning' | 'business_worse' | 'date'

export type Figure = { key: string; label: string; value: number | null; unit: string; text: string; to: string; filed: string; source: string; why: string } // null: unknown, and why

export type ReasonCondition = {
  id: string
  kind: ConditionKind
  value?: number
  key?: string
  date?: string
  label: string
  state: 'holding' | 'broken' | 'unknown'
  text: string
  brokenOn?: string
  brokenAs?: string
}

export type ReasonFact = { key: string; label: string; then: Figure; now: Figure; change: number | null; changeText: string; way: '' | 'better' | 'worse'; note: string }

export type ReasonCheck = {
  state: ReasonState
  headline: string
  why: string[]
  onlyPrice: boolean
  newReport: boolean
  split: number
  conditions: ReasonCondition[]
  facts: ReasonFact[] // in a list: the price only
  answers: { key: 'business' | 'cheap' | 'pressure'; then: PartSum; now: PartSum }[]
  signs: { key: string; label: string; then: string; now: string; text: string }[]
  priceDate: string
}

export type Reason = {
  id: string
  symbol: string
  name: string
  known: boolean
  company: boolean // false: a coin or a fund, which reports no accounts
  side: ReasonSide
  origin: ReasonOrigin
  words: string
  savedAt: string
  reviewOn: string
  reviewedAt: string | null
  due: boolean
  closedAt: string | null
  outcome: '' | ReasonOutcome
  happened: string
  check: ReasonCheck // of today; of the day it was closed once it is
  note: { status: 'running' | 'done' | 'failed'; text: string; at: string } | null
  noteCost: number
  canNote: boolean
}

export type ReasonPage = { reasons: Reason[]; open: number; closed: number; more: boolean; record: Record<ReasonOutcome, number> }

export type ReasonChoice = { kind: ConditionKind; label: string; unit: string; suggest: number | null; now: string; why: string; keys: { key: string; label: string }[] }

export type ReasonChoices = {
  symbol: string
  name: string
  company: boolean
  facts: Figure[]
  conditions: ReasonChoice[]
  open: { id: string; side: ReasonSide; words: string; state: ReasonState }[]
}

export type ReasonDraft = {
  symbol: string
  side: ReasonSide
  origin: ReasonOrigin
  words: string
  reviewOn: string
  conditions: { kind: ConditionKind; value?: number; key?: string; date?: string }[]
}

const at = (id: string) => `/api/reasons/${encodeURIComponent(id)}`

export const reasonsApi = {
  list: (query: { show?: 'open' | 'closed'; offset?: number } = {}, signal?: AbortSignal) => get<ReasonPage>(`/api/reasons${qs(query)}`, signal),
  choices: (symbol: string, side: ReasonSide, signal?: AbortSignal) => get<ReasonChoices>(`/api/reasons/choices${qs({ symbol, side })}`, signal),
  one: (id: string, signal?: AbortSignal) => get<{ reason: Reason }>(at(id), signal),
  save: (draft: ReasonDraft) => request<{ reason: Reason }>('POST', '/api/reasons', draft),
  review: (id: string, reviewOn: string) => request<{ reason: Reason }>('POST', `${at(id)}/review`, { reviewOn }),
  close: (id: string, outcome: ReasonOutcome, happened: string) => request<{ reason: Reason }>('POST', `${at(id)}/close`, { outcome, happened }),
  explain: (id: string) => request<{ reason: Reason; credits: Credits }>('POST', `${at(id)}/note`, {}),
  remove: (id: string) => request<void>('DELETE', at(id)),
}

export const OUTCOME_LABEL: Record<ReasonOutcome, string> = { right: 'I was right', partly: 'Partly right', wrong: 'I was wrong', unclear: "Can't say" }

/** The calendar day `days` from now, in the server's calendar (UTC), as a date field wants it. */
export const inDays = (days: number) => new Date(Date.now() + days * 86_400_000).toISOString().slice(0, 10)
export const REVIEW_DAYS = 90
export const MAX_AHEAD = 3 * 365
export const MAX_WORDS = 2000
