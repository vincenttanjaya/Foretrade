// Moments marked on the bars: the user's entries and exits, earnings, notes.
import type { SeriesMarker, UTCTimestamp } from 'lightweight-charts'
import type { Candle } from '../../../lib/types'
import { indexOfTime } from './geometry'

/** `t` in unix seconds; `text` is what the legend says at that bar, e.g. "Bought 0.5 at $171.20". */
export type ChartEvent = { t: number; kind: 'earnings' | 'buy' | 'sell' | 'note'; text: string }

const LOOK = {
  buy: { label: 'Buy', position: 'belowBar', shape: 'arrowUp', color: '--up' },
  sell: { label: 'Sell', position: 'aboveBar', shape: 'arrowDown', color: '--down' },
  earnings: { label: 'Earnings', position: 'aboveBar', shape: 'square', color: '--accent' },
  note: { label: 'Note', position: 'aboveBar', shape: 'circle', color: '--muted' },
} as const

/** Events by the loaded bar that holds them; one before the first bar shows once its history is loaded. */
export function eventsByBar(events: ChartEvent[], bars: Candle[], step: number) {
  const out = new Map<number, ChartEvent[]>()
  for (const e of events) {
    const i = indexOfTime(bars, e.t, step)
    if (!(i >= 0 && i < bars.length)) continue
    out.set(i, [...(out.get(i) ?? []), e])
  }
  return out
}

/** One marker per bar and kind, "Buy ×3" for several. The library needs them in time order. */
export function markersOf(byBar: Map<number, ChartEvent[]>, bars: Candle[], css: (name: string) => string): SeriesMarker<UTCTimestamp>[] {
  return [...byBar].sort(([a], [b]) => a - b).flatMap(([i, list]) =>
    (Object.keys(LOOK) as ChartEvent['kind'][]).flatMap((kind) => {
      const n = list.filter((e) => e.kind === kind).length
      const { label, color, position, shape } = LOOK[kind]
      return n ? [{ time: bars[i].t as UTCTimestamp, position, shape, color: css(color), text: n > 1 ? `${label} ×${n}` : label }] : []
    }),
  )
}
