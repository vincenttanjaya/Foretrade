// The position watch (docs/API-CONTRACT.md "Position watch"): types, client, and what its settings may be.
import { get, request } from './api'
import type { LivePosition } from './live'
import type { Position } from './types'

export type WatchStep = { pct: number; days: number }
export type WatchSettings = {
  liquidation: { on: boolean; steps: WatchStep[] }
  noStop: { on: boolean; minutes: number }
  stopBeyond: { on: boolean }
  break: { on: boolean; hours: number }
  results: { on: boolean; days: number }
  funding: { on: boolean; marginPct: number; dayPct: number }
  blind: { on: boolean }
}

export type WatchedPosition = {
  id: string
  account: 'real' | 'paper'
  accountId: string
  entryId: string // of one entered by hand, else ''
  symbol: string
  contract: string
  marginMode: 'cross' | 'isolated' | ''
  side: 'long' | 'short'
  leverage: number // 0 = unknown
  status: 'danger' | 'careful' | 'unseen' | 'watching'
  awayPct: number | null // null = unknown, or nothing liquidates it
  normalDayPct: number | null
  notes: { check: string; text: string; about: string }[]
  snoozedUntil: string | null
  checkedAt: string
}

export type PositionWatch = { settings: WatchSettings; defaults: WatchSettings; positions: WatchedPosition[] }

const path = '/api/position-watch'

export const positionWatch = {
  get: (signal?: AbortSignal) => get<PositionWatch>(path, signal),
  save: (s: WatchSettings) => request<{ settings: WatchSettings }>('PUT', `${path}/settings`, s).then((r) => r.settings),
  /** Quiet about one position; 0 hours ends it. */
  snooze: (id: string, hours: number) => request<{ position: WatchedPosition }>('PUT', `${path}/positions/${encodeURIComponent(id)}/snooze`, { hours }).then((r) => r.position),
}

/** What the watch knows of a real position, if it has looked at it. */
export const watchedReal = (list: WatchedPosition[], p: LivePosition) =>
  list.find(
    (w) => w.account === 'real' && w.accountId === p.accountId && w.side === p.side && (p.id ? w.entryId === p.id : w.contract === p.venueSymbol && (w.marginMode === 'isolated') === (p.marginMode === 'isolated')),
  )

export const watchedPaper = (list: WatchedPosition[], p: Position) =>
  list.find((w) => w.account === 'paper' && w.symbol === p.symbol && w.side === (p.qty > 0 ? 'long' : 'short'))

/** What is wrong with the settings, by field; the server's own limits. A field typed empty is NaN. */
export function watchErrors(s: WatchSettings): Record<string, string> {
  const wrong: Record<string, string> = {}
  const range = (key: string, x: number, min: number, max: number) => {
    if (!(x >= min && x <= max)) wrong[key] = `From ${min} to ${max}.`
  }
  s.liquidation.steps.forEach((step, i) => {
    range(`step${i}`, step.pct, 0.2, 50)
    if (!(step.days >= 0 && step.days <= 10)) wrong[`step${i}`] = 'Normal days go from 0 to 10.'
    const before = s.liquidation.steps[i - 1]
    if (!wrong[`step${i}`] && before && !(step.pct < before.pct && step.days <= before.days)) wrong[`step${i}`] = 'Each step has to be nearer than the one before.'
  })
  range('noStop', s.noStop.minutes, 1, 1440)
  range('break', s.break.hours, 1, 72)
  range('results', s.results.days, 1, 14)
  range('marginPct', s.funding.marginPct, 1, 500)
  range('dayPct', s.funding.dayPct, 0.1, 100)
  return wrong
}
