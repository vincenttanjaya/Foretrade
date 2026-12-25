// The indicator lines of a chart and the symbol it is compared with: which series exist, in which pane, and their numbers.
import { HistogramSeries, LineSeries, LineStyle, PriceScaleMode, type IChartApi, type ISeriesApi, type UTCTimestamp } from 'lightweight-charts'
import type { Candle, ChartInterval } from '../../../lib/types'
import { atr, bollinger, closesAt, ema, hasSessions, macd, rsi, sma, vwap } from './indicators'
import type { Average, Prefs } from './prefs'

/** Pixels an indicator pane adds under the price chart. */
export const PANE_PX = 92

// Gold, blue and pink pass a colour-blind check against each other in both themes; the bands and the comparison are
// neutral. Every line is also named in the legend. Green and red stay reserved for gains and losses.
export const COLORS = { avg0: '--accent', avg1: '#3B6FD8', vwap: '#D9467A', boll: '--muted', peer: '--text' } as const

export type PaneKey = 'rsi' | 'macd' | 'atr'
export const panesOf = (p: Prefs) => (['rsi', 'macd', 'atr'] as const).filter((k) => p[k].on)

type Values = Record<string, number[]>
const average = (v: number[], a: Average) => (a.type === 'EMA' ? ema : sma)(v, a.length)

/** Every number the settings ask for. The two averages always, so switching one on needs no reload. */
export function compute(p: Prefs, interval: ChartInterval, bars: Candle[]): Values {
  const closes = bars.map((b) => b.c)
  const out: Values = { avg0: average(closes, p.averages[0]), avg1: average(closes, p.averages[1]) }
  if (p.vwap && hasSessions(interval)) out.vwap = vwap(bars)
  if (p.bollinger.on) {
    const b = bollinger(closes, p.bollinger.length, p.bollinger.width)
    Object.assign(out, { bollUpper: b.upper, bollMid: b.mid, bollLower: b.lower })
  }
  if (p.rsi.on) out.rsi = rsi(closes, p.rsi.length)
  if (p.macd.on) {
    const m = macd(closes, p.macd.fast, p.macd.slow, p.macd.signal)
    Object.assign(out, { macdHist: m.macd.map((x, i) => x - m.signal[i]), macd: m.macd, macdSignal: m.signal })
  }
  if (p.atr.on) out.atr = atr(bars, p.atr.length)
  return out
}

type Series = ISeriesApi<'Line'> | ISeriesApi<'Histogram'>
const LINE = { lineWidth: 1, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false } as const
const paneOf = (key: string): PaneKey | null => (key.startsWith('macd') ? 'macd' : key === 'rsi' || key === 'atr' ? key : null)

/** Owns every series beside the candles and the volume. `css` resolves a colour token. */
export class Overlays {
  private readonly made = new Map<string, Series>()
  private values: Values = {}
  private panes: readonly PaneKey[] = []
  private peer: Candle[] | null = null
  private bars: Candle[] = []
  private priceFormat: { type: 'price'; precision: number; minMove: number } | undefined

  constructor(
    private readonly chart: IChartApi,
    private readonly css: (name: string) => string,
  ) {
    for (const key of ['avg0', 'avg1']) this.made.set(key, chart.addSeries(LineSeries, { ...LINE, visible: false }))
  }

  /** The value of a line at bar `i`; NaN when it has none there. */
  at = (key: string, i: number) => this.values[key]?.[i] ?? Number.NaN

  /** Draws every line afresh from `bars`. */
  paint(p: Prefs, interval: ChartInterval, bars: Candle[]) {
    this.bars = bars
    this.values = compute(p, interval, bars)
    if (this.peer) this.values.peer = closesAt(bars, this.peer)
    const wanted = panesOf(p)
    if (wanted.join() !== this.panes.join()) {
      for (const key of [...this.made.keys()]) if (paneOf(key)) this.drop(key) // a pane goes with its last series
      this.panes = wanted
    }
    for (const key of [...this.made.keys()]) if (!(key in this.values)) this.drop(key)
    for (const [key, v] of Object.entries(this.values)) {
      const points = v.flatMap((value, i) => (Number.isFinite(value) ? [this.point(key, bars[i].t, value)] : []))
      this.series(key).setData(points as never)
    }
    this.sizePanes()
  }

  /**
   * Moves the last point of every line to the live bar.
   * ponytail: works each line out again over all loaded bars (well under a millisecond per 1,000); keep running sums if
   * someone pages back tens of thousands of bars and the chart lags.
   */
  update(p: Prefs, interval: ChartInterval, bars: Candle[]) {
    this.bars = bars
    this.values = compute(p, interval, bars)
    if (this.peer) this.values.peer = closesAt(bars, this.peer)
    const i = bars.length - 1
    for (const [key, v] of Object.entries(this.values)) {
      if (Number.isFinite(v[i])) this.series(key).update(this.point(key, bars[i].t, v[i]) as never)
    }
  }

  /** The other symbol's bars, or null to stop comparing. Both then read as % change since the left edge of the screen. */
  compare(peer: Candle[] | null) {
    this.peer = peer?.length ? peer : null
    this.chart.priceScale('right').applyOptions({ mode: this.peer ? PriceScaleMode.Percentage : PriceScaleMode.Normal })
    if (!this.peer) {
      delete this.values.peer
      this.drop('peer')
      return
    }
    this.values.peer = closesAt(this.bars, this.peer)
    this.series('peer').setData(this.values.peer.flatMap((value, i) => (Number.isFinite(value) ? [this.point('peer', this.bars[i].t, value)] : [])) as never)
  }

  /** The averages' switches: hidden, not removed. */
  show(p: Prefs) {
    for (const i of [0, 1] as const) this.made.get(`avg${i}`)!.applyOptions({ visible: p.averages[i].on })
  }

  /** The price's decimals, for every line on the price's own scale. */
  format(priceFormat: { type: 'price'; precision: number; minMove: number }) {
    if (this.priceFormat?.precision === priceFormat.precision) return
    this.priceFormat = priceFormat
    for (const [key, s] of this.made) if (!paneOf(key)) s.applyOptions({ priceFormat })
  }

  recolor() {
    for (const [key, s] of this.made) if (key !== 'macdHist') s.applyOptions({ color: this.color(key) })
  }

  private color(key: string) {
    if (key.startsWith('boll')) return this.css(COLORS.boll)
    if (key === 'macdSignal') return this.css(COLORS.avg0)
    return this.css(COLORS[key as keyof typeof COLORS] ?? COLORS.avg1)
  }

  private point(key: string, t: number, value: number) {
    const time = t as UTCTimestamp
    return key === 'macdHist' ? { time, value, color: `${this.css(value >= 0 ? '--up' : '--down')}66` } : { time, value }
  }

  private series(key: string): Series {
    const own = this.made.get(key)
    if (own) return own
    const pane = paneOf(key)
    const at = pane ? 1 + this.panes.indexOf(pane) : 0
    let s: Series
    if (key === 'macdHist') s = this.chart.addSeries(HistogramSeries, { priceScaleId: pane!, priceLineVisible: false, lastValueVisible: false }, at)
    else {
      s = this.chart.addSeries(
        LineSeries,
        {
          ...LINE,
          ...(!pane && this.priceFormat && { priceFormat: this.priceFormat }),
          color: this.color(key),
          // An indicator's own scale has no axis: the price axis writes the currency after every number. The legend has the value.
          ...(pane && { priceScaleId: pane, lineWidth: 1.5 as never }),
          ...(key === 'peer' && { lineWidth: 2 }),
          ...((key === 'vwap' || key === 'bollMid') && { lineStyle: LineStyle.Dashed }),
          // RSI always shows its whole range, so the 30 and 70 lines stay put.
          ...(key === 'rsi' && { autoscaleInfoProvider: () => ({ priceRange: { minValue: 0, maxValue: 100 } }) }),
        },
        at,
      )
      if (key === 'rsi')
        for (const price of [30, 70]) s.createPriceLine({ price, color: this.css('--muted'), lineWidth: 1, lineStyle: LineStyle.Dotted, axisLabelVisible: false, title: '' })
    }
    if (pane) s.priceScale().applyOptions({ scaleMargins: { top: 0.2, bottom: 0.08 } })
    this.made.set(key, s)
    return s
  }

  private drop(key: string) {
    const s = this.made.get(key)
    if (!s) return
    this.made.delete(key)
    this.chart.removeSeries(s)
  }

  private sizePanes() {
    const panes = this.chart.panes()
    if (panes.length < 2) return
    const el = this.chart.chartElement()
    const total = el.clientHeight || 1
    panes.forEach((pane, i) => pane.setStretchFactor(i ? PANE_PX : Math.max(total - PANE_PX * (panes.length - 1), PANE_PX)))
  }
}
