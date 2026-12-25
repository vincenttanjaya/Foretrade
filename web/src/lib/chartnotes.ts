// Drawings kept on a symbol's chart (contract "Chart drawings"), and moving a price alert's level.
import { request } from './api'
import type { Alert } from './types'

export type DrawingKind = 'hline' | 'trend' | 'zone' | 'fib' | 'text'
export type DrawingColor = 'gold' | 'blue' | 'green' | 'red' | 'gray'
/** `t`: a bar's open time (unix seconds), past the last bar for a point in the future; `price` in the drawing's currency. */
export type DrawingPoint = { t: number; price: number }
export type Drawing = {
  id: string // the browser's own UUID, so an undo puts the same drawing back
  symbol: string
  kind: DrawingKind
  points: DrawingPoint[] // 1 for a line across the chart or a note, else 2
  currency: string // the chart's when it was drawn
  color: DrawingColor
  text: string // a note's words, at most 200
}
export const MAX_NOTE = 200

const path = (id: string) => `/api/chart/drawings/${encodeURIComponent(id)}`
export const chartnotes = {
  list: (symbol: string, signal?: AbortSignal) => request<{ drawings: Drawing[] }>('GET', `/api/chart/drawings?symbol=${encodeURIComponent(symbol)}`, undefined, signal),
  save: ({ id, symbol, kind, points, currency, color, text }: Drawing) => request<{ drawing: Drawing }>('PUT', path(id), { symbol, kind, points, currency, color, text }),
  remove: (id: string) => request<void>('DELETE', path(id)),
}

/** Moves an active price alert or limit order; `price` is in the alert's own currency. */
export const moveAlert = (id: string, price: number) => request<{ alert: Alert }>('PATCH', `/api/alerts/${encodeURIComponent(id)}`, { price })

// The ticket, the alert dialog and the chart each set alerts: whoever changes one says so, and the others read them again.
const listeners = new Set<() => void>()
/** `by`: the listener that already has the change. */
export const alertsChanged = (by?: () => void) => listeners.forEach((f) => f !== by && f())
export function onAlertsChanged(f: () => void) {
  listeners.add(f)
  return () => void listeners.delete(f)
}
