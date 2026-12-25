// The chart tools' arithmetic: times to bar positions, label stacking, hit tests, and what a pointer's height means as a
// price. No DOM and no chart library here; checked by geometry.test.ts.
import { stackLabels } from '../../../components/ui/LineChart'
import type { Candle } from '../../../lib/types'

export type Px = { x: number; y: number }
export type Side = 'long' | 'short'

/** Average seconds from one bar to the next. A stock's bars skip nights and weekends, so the interval would be too short. */
const spacing = (bars: Candle[], step: number) => (bars.length > 1 ? (bars[bars.length - 1].t - bars[0].t) / (bars.length - 1) : step)
const SLACK = 0.01 // of a bar: a time is whole seconds, so a position worked back from one lands just beside its bar

/**
 * The position (0 = the first loaded bar) of the bar that holds time `t`: a level drawn at 14:00 on the hourly chart is
 * on that day's bar of the daily one. Before the loaded history and after the last bar it is an estimate at the bars'
 * average spacing, exact again once those bars are loaded.
 */
export function indexOfTime(bars: Candle[], t: number, step = 3600) {
  if (!bars.length) return Number.NaN
  const first = bars[0].t
  const last = bars[bars.length - 1].t
  const gap = spacing(bars, step)
  if (t < first) return -Math.ceil((first - t) / gap - SLACK)
  if (t >= last) return bars.length - 1 + Math.floor((t - last) / gap + SLACK)
  let lo = 0
  let hi = bars.length - 1 // bars[lo].t <= t < bars[hi].t
  while (hi - lo > 1) {
    const mid = (lo + hi) >> 1
    if (bars[mid].t <= t) lo = mid
    else hi = mid
  }
  return lo
}

/** The time of the bar at a position, the reverse of indexOfTime. */
export function timeOfIndex(bars: Candle[], index: number, step = 3600) {
  if (!bars.length) return Number.NaN
  const i = Math.round(index)
  if (bars[i]) return bars[i].t
  const gap = spacing(bars, step)
  return i < 0 ? Math.floor(bars[0].t + i * gap) : Math.ceil(bars[bars.length - 1].t + (i - bars.length + 1) * gap)
}

/** The bar's open, high, low or close nearest `price` when it is within `reach`; else `price`. */
export function snapPrice(bar: Candle | undefined, price: number, reach: number) {
  if (!bar) return price
  const near = [bar.h, bar.l, bar.c, bar.o].reduce((a, b) => (Math.abs(b - price) < Math.abs(a - price) ? b : a))
  return Math.abs(near - price) <= reach ? near : price
}

/**
 * The price under a dragged line, or null when the chart has none there. `grab` is how far from the line the pointer took
 * hold of its handle, so the line does not jump to the finger; the line stays inside the pane (0..height).
 */
export function priceAtDrag(priceAt: (y: number) => number | null, pointerY: number, grab: number, height: number, round: (p: number) => number) {
  const p = priceAt(Math.min(Math.max(pointerY - grab, 0), height))
  const r = p == null || !Number.isFinite(p) ? Number.NaN : round(p)
  return r > 0 ? r : null
}

export type Chip = { id: string; y: number; rank: number }
export type Placed = { id: string; y: number; at: number; off: 'up' | 'down' | null }

/**
 * Where each level's label goes: at its line (`at`), pushed apart to `gap` px so none covers another, a level outside the
 * pane held at that edge (`off`). With more labels than fit, the lowest ranks keep theirs; the rest are counted in `more`.
 */
export function placeChips(chips: Chip[], gap: number, top: number, bottom: number): { placed: Placed[]; more: number } {
  const room = Math.max(1, Math.floor((bottom - top) / gap))
  const kept = chips.length > room ? [...chips].sort((a, b) => a.rank - b.rank).slice(0, room) : chips
  // In price order first: several held at one edge would otherwise keep the order they came in.
  const inside = kept.toSorted((a, b) => a.y - b.y).map((c) => ({ id: c.id, at: c.y, y: Math.min(Math.max(c.y, top), bottom) - top, off: c.y < 0 ? ('up' as const) : c.y > bottom + gap / 2 ? ('down' as const) : null }))
  return { placed: stackLabels(inside, gap, bottom - top).map((c) => ({ ...c, y: c.y + top })), more: chips.length - kept.length }
}

export const FIB = [0, 0.236, 0.382, 0.5, 0.618, 0.786, 1]
/** Retracement levels of a move from `from` to `to`: 0% where it ended, 100% where it began. */
export const fibLevels = (from: number, to: number) => FIB.map((r) => ({ r, price: to + (from - to) * r }))

/** Which rows of a stack get a label when lines are `gap` px apart or less: the first in `order` win, so none covers another. */
export function roomFor(rows: number[], gap: number, order: number[]): Set<number> {
  const kept = new Set<number>()
  for (const i of order) if (Number.isFinite(rows[i]) && [...kept].every((k) => Math.abs(rows[k] - rows[i]) >= gap)) kept.add(i)
  return kept
}
/** The levels of FIB by how much they are watched: the ends, the half, 61.8%, then the rest. */
export const FIB_ORDER = [0, 6, 3, 4, 2, 5, 1]

export type Move = { change: number; pct: number; bars: number; marginPct: number }
/** What a move from `a` to `b` is worth: in percent, and as a share of the margin of a `side` position at `leverage`. */
export function measure(a: number, b: number, bars: number, leverage: number, side: Side): Move {
  const pct = (b / a - 1) * 100
  return { change: b - a, pct, bars, marginPct: pct * leverage * (side === 'long' ? 1 : -1) }
}

/** "8 h", "3 d 4 h": how long a span of bars lasts. */
export function spanText(seconds: number) {
  const s = Math.abs(seconds)
  const part = (n: number, unit: string) => `${n} ${unit}`
  if (s < 3600) return part(Math.round(s / 60), 'min')
  const h = Math.round(s / 3600)
  if (h < 48) return part(h, 'h')
  const d = Math.floor(h / 24)
  return d < 14 && h % 24 ? `${part(d, 'd')} ${part(h % 24, 'h')}` : part(d, 'd')
}

function toSegment(p: Px, a: Px, b: Px) {
  const dx = b.x - a.x
  const dy = b.y - a.y
  const len = dx * dx + dy * dy
  const k = len ? Math.min(Math.max(((p.x - a.x) * dx + (p.y - a.y) * dy) / len, 0), 1) : 0
  return Math.hypot(p.x - a.x - k * dx, p.y - a.y - k * dy)
}

export type Shape = { kind: 'hline' | 'trend' | 'zone' | 'fib' | 'text'; points: Px[]; /** a note's box */ box?: { w: number; h: number }; /** a retracement's line heights */ rows?: number[] }

/** How far (px) `p` is from a drawing's lines; a note counts as its whole box. A zone is hit on its edges, so its inside stays free to tap. */
export function distance(p: Px, s: Shape, width: number): number {
  const [a, b] = s.points
  if (!a || !Number.isFinite(a.x + a.y)) return Infinity
  if (s.kind === 'hline') return Math.abs(p.y - a.y)
  if (s.kind === 'text') {
    const { w, h } = s.box ?? { w: 0, h: 0 }
    return Math.hypot(Math.max(a.x - p.x, 0, p.x - a.x - w), Math.max(a.y - h - p.y, 0, p.y - a.y))
  }
  if (!b || !Number.isFinite(b.x + b.y)) return Infinity
  if (s.kind === 'trend') return toSegment(p, a, b)
  if (s.kind === 'fib') {
    const x = Math.min(a.x, b.x)
    return Math.min(...(s.rows ?? []).map((y) => toSegment(p, { x, y }, { x: Math.max(width, x), y })))
  }
  const corners: Px[] = [a, { x: b.x, y: a.y }, b, { x: a.x, y: b.y }]
  return Math.min(...corners.map((c, i) => toSegment(p, c, corners[(i + 1) % 4])))
}

/** The index of the drawing nearest `p` within `reach` px, the newest of equals; -1 for none. */
export function hit(p: Px, shapes: Shape[], width: number, reach: number) {
  let best = -1
  let least = reach
  shapes.forEach((s, i) => {
    const d = distance(p, s, width)
    if (d <= least) [best, least] = [i, d]
  })
  return best
}
