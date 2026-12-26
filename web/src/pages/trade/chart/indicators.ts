// The chart's indicators, by the same formulas as api/internal/market/indicators.go: both are held to the numbers in
// indicator-cases.json (indicators.test.ts here, api/internal/chartnotes/indicators_test.go there). Each output has the
// input's length, with NaN until the indicator has enough bars.
import type { Candle, ChartInterval } from '../../../lib/types'

const nans = (n: number) => new Array<number>(n).fill(Number.NaN)

export function sma(v: number[], n: number) {
  const out = nans(v.length)
  let sum = 0
  for (let i = 0; i < v.length; i++) {
    sum += v[i]
    if (i >= n) sum -= v[i - n]
    if (i >= n - 1) out[i] = sum / n
  }
  return out
}

/** Seeded with the average of the first n values, then smoothed by 2/(n+1); leading NaNs are skipped (MACD's signal). */
export function ema(v: number[], n: number) {
  const out = nans(v.length)
  let start = 0
  while (start < v.length && Number.isNaN(v[start])) start++
  if (v.length - start < n) return out
  let prev = 0
  for (let i = start; i < start + n; i++) prev += v[i] / n
  out[start + n - 1] = prev
  const k = 2 / (n + 1)
  for (let i = start + n; i < v.length; i++) out[i] = prev = v[i] * k + prev * (1 - k)
  return out
}

/** Wilder's RSI. */
export function rsi(v: number[], n: number) {
  const out = nans(v.length)
  if (v.length <= n) return out
  let gain = 0
  let loss = 0
  for (let i = 1; i < v.length; i++) {
    const d = v[i] - v[i - 1]
    const w = i <= n ? 1 : n - 1 // the first n changes add up to a mean, the rest are smoothed in
    gain = i <= n ? gain + Math.max(d, 0) / n : (gain * w + Math.max(d, 0)) / n
    loss = i <= n ? loss + Math.max(-d, 0) / n : (loss * w + Math.max(-d, 0)) / n
    if (i >= n) out[i] = gain === 0 && loss === 0 ? 50 : loss === 0 ? 100 : 100 - 100 / (1 + gain / loss)
  }
  return out
}

/** Wilder's average true range; the first one is at bar n, as a true range needs the close before it. */
export function atr(c: Candle[], n: number) {
  const out = nans(c.length)
  if (c.length <= n) return out
  let avg = 0
  for (let i = 1; i < c.length; i++) {
    const prev = c[i - 1].c
    const range = Math.max(c[i].h - c[i].l, Math.abs(c[i].h - prev), Math.abs(c[i].l - prev))
    avg = i <= n ? avg + range / n : (avg * (n - 1) + range) / n
    if (i >= n) out[i] = avg
  }
  return out
}

/** SMA(n) ± k population standard deviations. */
export function bollinger(v: number[], n: number, k: number) {
  const mid = sma(v, n)
  const upper = nans(v.length)
  const lower = nans(v.length)
  for (let i = n - 1; i < v.length; i++) {
    let ss = 0
    for (let j = i - n + 1; j <= i; j++) ss += (v[j] - mid[i]) ** 2
    const sd = Math.sqrt(ss / n)
    upper[i] = mid[i] + k * sd
    lower[i] = mid[i] - k * sd
  }
  return { upper, mid, lower }
}

/** EMA(fast) − EMA(slow), and its own EMA as the signal. */
export function macd(v: number[], fast: number, slow: number, signal: number) {
  const f = ema(v, fast)
  const s = ema(v, slow)
  const line = v.map((_, i) => f[i] - s[i])
  return { macd: line, signal: ema(line, signal) }
}

/**
 * The volume-weighted average of each bar's (high + low + close) / 3 since its session began. A session is a UTC day: a
 * perp and a coin trade round the clock, and no stock exchange we show has a regular session that crosses 00:00 UTC.
 * A session's bars before its first traded volume have no average.
 */
export function vwap(c: Candle[]) {
  let day = -1
  let volume = 0
  let paid = 0
  return c.map((b) => {
    const d = Math.floor(b.t / 86_400)
    if (d !== day) [day, volume, paid] = [d, 0, 0]
    volume += b.v
    paid += (b.v * (b.h + b.l + b.c)) / 3
    return volume > 0 ? paid / volume : Number.NaN
  })
}
export const hasSessions = (interval: ChartInterval) => interval === '15m' || interval === '1h' || interval === '4h'

/** Another symbol's closes on these bars' times: the last one known at each bar, NaN before its first. */
export function closesAt(bars: Candle[], other: Candle[]) {
  let j = -1
  return bars.map((b) => {
    while (j + 1 < other.length && other[j + 1].t <= b.t) j++
    return j < 0 ? Number.NaN : other[j].c
  })
}
