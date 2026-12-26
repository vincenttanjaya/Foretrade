import { useEffect, useRef, useState } from 'react'
import { CandlestickSeries, ColorType, createChart, createSeriesMarkers, LineStyle, TickMarkType, type IChartApi, type IPriceLine, type ISeriesApi, type ISeriesMarkersPluginApi, type SeriesMarker, type Time, type UTCTimestamp } from 'lightweight-charts'
import { useAuth } from '../../lib/auth'
import { barDate, fmtPx, type FillKind, type PracticeFill, type Round } from '../../lib/practice'
import { useTheme } from '../../lib/theme'
import type { Candle } from '../../lib/types'
import { Overlays } from '../trade/chart/overlays'
import { IndicatorPanel, ToolButton } from '../trade/chart/panels'
import { usePrefs } from '../trade/chart/prefs'
import { pricePrecision } from '../trade/util'

const cssVar = (name: string) => getComputedStyle(document.documentElement).getPropertyValue(name).trim()
const DAY = 86_400
/** A bar's place on the axis. The round has no dates, so bars stand a "day" apart whatever their size; the labels say which day it is. */
const at = (i: number) => ((i + 1) * DAY) as UTCTimestamp
const index = (t: Time) => Math.round((t as number) / DAY) - 1

const WORDS: Partial<Record<FillKind, string>> = { stop: 'Stop', target: 'Target', liquidation: 'Liquidated', close: 'Close', end: 'End' }

/** One arrow per fill, its word beside it; fills of one bar and direction share an arrow. */
export function markersFor(fills: PracticeFill[], colors: { up: string; down: string }): SeriesMarker<Time>[] {
  const out = new Map<string, SeriesMarker<Time>>()
  for (const f of fills) {
    const buy = f.side === 'buy'
    const word = WORDS[f.kind] ?? (buy ? 'Buy' : 'Sell')
    const key = `${f.bar}:${f.side}`
    const text = out.get(key)?.text
    out.set(key, {
      time: at(f.bar),
      position: buy ? 'belowBar' : 'aboveBar',
      shape: buy ? 'arrowUp' : 'arrowDown',
      color: buy ? colors.up : colors.down,
      text: text && text !== word ? `${text}, ${word}` : word,
    })
  }
  return [...out.values()].sort((a, b) => (a.time as number) - (b.time as number))
}

/** The round's bars with its fills, levels and the user's own indicators. Bars after the last step are drawn faint. */
export function PracticeChart({ round: r }: { round: Round }) {
  const el = useRef<HTMLDivElement>(null)
  const { theme } = useTheme()
  const { user } = useAuth()
  const [prefs, setPrefs] = usePrefs(user?.id ?? null)
  const [open, setOpen] = useState(false)
  const chart = useRef<{ api: IChartApi; series: ISeriesApi<'Candlestick'>; overlays: Overlays; markers: ISeriesMarkersPluginApi<Time>; lines: IPriceLine[]; levels: number[]; drawn: number } | null>(null)
  const seen = useRef(r)
  seen.current = r
  const last = r.start + r.bar // the last bar that was played
  const from = r.reveal?.from

  useEffect(() => {
    const [muted, border] = ['--muted', '--border'].map(cssVar)
    const label = (t: Time) => {
      const now = seen.current
      const day = now.candles[index(t)]?.day
      if (day == null) return ''
      if (now.reveal?.from) return new Date(barDate(now.reveal.from, day)).toLocaleDateString('en-US', { timeZone: 'UTC', month: 'short', day: 'numeric', year: '2-digit' })
      return `Day ${day}`
    }
    const api = createChart(el.current!, {
      autoSize: true,
      layout: { background: { type: ColorType.Solid, color: 'transparent' }, textColor: muted, fontFamily: "'JetBrains Mono', ui-monospace, monospace", fontSize: 11 },
      grid: { vertLines: { visible: false }, horzLines: { color: border } },
      rightPriceScale: { borderVisible: false, scaleMargins: { top: 0.12, bottom: 0.1 } },
      timeScale: { borderVisible: false, rightOffset: 3, tickMarkFormatter: (t: Time, _: TickMarkType) => label(t) },
      localization: { timeFormatter: label },
      handleScroll: { vertTouchDrag: false }, // a vertical swipe scrolls the page
    })
    const precision = pricePrecision(seen.current.candles[seen.current.start]?.c ?? 100)
    const format = { type: 'price', precision, minMove: 10 ** -precision } as const
    const [up, down] = ['--up', '--down'].map(cssVar)
    const series = api.addSeries(CandlestickSeries, {
      borderVisible: false, upColor: up, downColor: down, wickUpColor: up, wickDownColor: down, priceLineVisible: false, priceFormat: format,
      autoscaleInfoProvider: (base: () => { priceRange: { minValue: number; maxValue: number } | null } | null) => {
        const info = base()
        if (!info?.priceRange) return info
        const all = [info.priceRange.minValue, info.priceRange.maxValue, ...(chart.current?.levels ?? [])]
        return { ...info, priceRange: { minValue: Math.min(...all), maxValue: Math.max(...all) } }
      },
    })
    const overlays = new Overlays(api, cssVar)
    overlays.format(format)
    chart.current = { api, series, overlays, markers: createSeriesMarkers(series, []), lines: [], levels: [], drawn: 0 }
    return () => {
      chart.current = null
      api.remove()
    }
  }, [theme, r.id, from])

  useEffect(() => {
    const c = chart.current
    if (!c) return
    const css = { up: cssVar('--up'), down: cssVar('--down'), muted: cssVar('--muted') }
    const faint = `${css.muted}66` // the tokens are #rrggbb
    const bar = (i: number) => {
      const b = r.candles[i]
      return { time: at(i), open: b.o, high: b.h, low: b.l, close: b.c, ...(i > last && { color: faint, wickColor: faint }) }
    }
    const n = r.candles.length
    const bars: Candle[] = r.candles.map((b, i) => ({ t: at(i) as number, o: b.o, h: b.h, l: b.l, c: b.c, v: 0 }))
    // One bar more is added to what is drawn, so the view stays where the user put it.
    if (c.drawn > 0 && n === c.drawn + 1) {
      c.series.update(bar(n - 1))
      c.overlays.update(prefs, '1d', bars)
    } else if (n !== c.drawn) {
      c.series.setData(r.candles.map((_, i) => bar(i)))
      const wide = (el.current?.clientWidth ?? 0) > 600
      if (r.status === 'finished') c.api.timeScale().setVisibleLogicalRange({ from: Math.max(r.start - 15, 0), to: n + 1 })
      else c.api.timeScale().setVisibleLogicalRange({ from: n - (wide ? 100 : 55), to: n + 3 })
    }
    c.drawn = n
    c.markers.setMarkers(markersFor(r.fills, css))
    for (const l of c.lines) c.series.removePriceLine(l)
    const p = r.position
    const lines = p
      ? [
          { price: p.entry, title: 'Entry', color: cssVar('--accent-ink'), lineStyle: LineStyle.Solid },
          ...(p.stop != null ? [{ price: p.stop, title: 'Stop', color: css.down, lineStyle: LineStyle.Dashed }] : []),
          ...(p.target != null ? [{ price: p.target, title: 'Target', color: css.up, lineStyle: LineStyle.Dashed }] : []),
          ...(p.liquidation != null ? [{ price: p.liquidation, title: 'Liquidation', color: css.down, lineStyle: LineStyle.Dotted }] : []),
        ]
      : []
    // A liquidation price far away would flatten the bars, so it only shows when it is in view.
    c.levels = p ? [p.entry, p.stop, p.target].filter((x) => x != null) : []
    c.lines = lines.map((l) => c.series.createPriceLine({ ...l, lineWidth: 1, axisLabelVisible: true }))
  }, [r, theme, last, from])

  useEffect(() => {
    const c = chart.current
    if (!c) return
    c.overlays.paint(prefs, '1d', r.candles.map((b, i) => ({ t: at(i) as number, o: b.o, h: b.h, l: b.l, c: b.c, v: 0 })))
    c.overlays.show(prefs)
    // New bars are added above; this is for the settings and a new chart.
  }, [prefs, theme, r.id, from])

  const now = r.candles[Math.min(last, r.candles.length - 1)]
  return (
    <div>
      <div
        ref={el}
        role="img"
        aria-label={`Price chart, ${r.candles.length} bars. ${r.reveal ? 'The round is over.' : `Now on bar ${r.bar} of ${r.bars}, last close ${fmtPx(now?.c)}.`}`}
        className="h-[42dvh] max-h-[460px] min-h-[240px] w-full md:h-[460px]"
      />
      <div className="flex justify-end px-3 pb-1">
        <ToolButton on={open} aria-expanded={open} onClick={() => setOpen(!open)}>
          Indicators
        </ToolButton>
      </div>
      {open && <IndicatorPanel prefs={prefs} onChange={setPrefs} interval="1d" vwap={false} />}
    </div>
  )
}
