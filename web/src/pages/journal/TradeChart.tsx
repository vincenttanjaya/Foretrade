import { useEffect, useMemo, useRef } from 'react'
import { CandlestickSeries, ColorType, createChart, createSeriesMarkers, LineStyle, TickMarkType, type IChartApi, type SeriesMarker, type Time, type UTCTimestamp } from 'lightweight-charts'
import { Skeleton } from '../../components/ui/Spinner'
import { api } from '../../lib/api'
import { fmtPrice } from '../../lib/format'
import { useRead, type JournalFill, type JournalTrade } from '../../lib/journal'
import { useTheme } from '../../lib/theme'
import type { Candle, Interval } from '../../lib/types'
import { BAR_SECONDS, pricePrecision } from '../trade/util'

const cssVar = (name: string) => getComputedStyle(document.documentElement).getPropertyValue(name).trim()
const PAD = 24 // bars shown before the entry and after the exit

/** The smallest bar that keeps the trade within about 160 of them, and the window to read. */
export function chartWindow(openedAt: string, closedAt: string | null, now = Date.now()): { interval: Interval; before: number; limit: number } {
  const from = Date.parse(openedAt) / 1000
  const to = closedAt ? Date.parse(closedAt) / 1000 : now / 1000
  const interval = (['15m', '1h', '4h'] as const).find((iv) => (to - from) / BAR_SECONDS[iv] <= 160) ?? '1d'
  const step = BAR_SECONDS[interval]
  const before = Math.ceil(Math.min(to + PAD * step, now / 1000 + step))
  return { interval, before, limit: Math.min(Math.ceil((before - from) / step) + PAD, 1000) }
}

/** One marker per bar and direction: the slices of an order are one arrow. An arrow's word says buy or sell. */
export function fillMarkers(fills: JournalFill[], bars: Candle[], colors: { up: string; down: string }): SeriesMarker<Time>[] {
  const out = new Map<string, SeriesMarker<Time>>()
  for (const f of fills) {
    const at = Date.parse(f.at) / 1000
    const bar = bars.findLast((c) => c.t <= at)
    if (!bar) continue
    const buy = f.side === 'buy'
    out.set(`${bar.t}:${f.side}`, {
      time: bar.t as UTCTimestamp,
      position: buy ? 'belowBar' : 'aboveBar',
      shape: buy ? 'arrowUp' : 'arrowDown',
      color: buy ? colors.up : colors.down,
      text: buy ? 'Buy' : 'Sell',
    })
  }
  return [...out.values()].sort((a, b) => (a.time as number) - (b.time as number))
}

/** The market while the trade was open, with its fills, average prices and first stop. */
export function TradeChart({ trade: t, fills }: { trade: JournalTrade; fills: JournalFill[] }) {
  const end = t.closedAt ?? (t.status === 'partial' ? (fills.at(-1)?.at ?? null) : null) // over, but its close isn't known
  const w = useMemo(() => chartWindow(t.openedAt, end), [t.openedAt, end])
  const { value, error } = useRead(`${t.symbol}:${w.interval}:${w.before}`, (signal) => api.candles(t.symbol, w.interval, w.limit, signal, undefined, w.before), 'The chart could not be loaded.')
  const bars = value?.candles
  if (error || (bars && !bars.length))
    return <p className="grid h-40 place-items-center px-6 text-center text-sm text-muted">{error ? `No chart: Foretrade could not read candles for ${t.symbol}.` : 'There are no candles for that time.'}</p>
  if (!bars) return <Skeleton className="h-[280px] w-full" />
  return <Drawn trade={t} fills={fills} bars={bars} interval={w.interval} />
}

function Drawn({ trade: t, fills, bars, interval }: { trade: JournalTrade; fills: JournalFill[]; bars: Candle[]; interval: Interval }) {
  const el = useRef<HTMLDivElement>(null)
  const { theme } = useTheme()

  useEffect(() => {
    const [up, down, muted, border, accent] = ['--up', '--down', '--muted', '--border', '--accent-ink'].map(cssVar)
    // Intraday times are the viewer's, a daily bar is a UTC day (as on the trade page).
    const show = (time: Time, o: Intl.DateTimeFormatOptions) => new Date((time as number) * 1000).toLocaleString('en-US', interval === '1d' ? { ...o, timeZone: 'UTC' } : o)
    const hm = { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' } as const
    const day = { month: 'short', day: 'numeric' } as const
    const precision = pricePrecision(t.entry)
    const chart: IChartApi = createChart(el.current!, {
      autoSize: true,
      layout: { background: { type: ColorType.Solid, color: 'transparent' }, textColor: muted, fontFamily: "'JetBrains Mono', ui-monospace, monospace", fontSize: 11 },
      grid: { vertLines: { visible: false }, horzLines: { color: border } },
      rightPriceScale: { borderVisible: false, scaleMargins: { top: 0.14, bottom: 0.14 } },
      timeScale: {
        borderVisible: false,
        timeVisible: true,
        tickMarkFormatter: (time: Time, type: TickMarkType) => show(time, type === TickMarkType.Year ? { year: 'numeric' } : type === TickMarkType.Month ? { month: 'short' } : type === TickMarkType.DayOfMonth ? day : hm),
      },
      localization: { timeFormatter: (time: Time) => show(time, interval === '1d' ? day : { ...day, ...hm }) },
      handleScroll: { vertTouchDrag: false }, // a vertical swipe scrolls the page
    })
    const lines = [
      { price: t.entry, title: 'Avg in', color: accent, lineStyle: LineStyle.Solid },
      ...(t.exit != null ? [{ price: t.exit, title: 'Avg out', color: muted, lineStyle: LineStyle.Solid }] : []),
      ...(t.stop != null ? [{ price: t.stop, title: t.stopFrom === 'plan' ? 'Planned stop' : 'First stop', color: down, lineStyle: LineStyle.Dotted }] : []),
    ]
    const series = chart.addSeries(CandlestickSeries, {
      borderVisible: false, upColor: up, downColor: down, wickUpColor: up, wickDownColor: down, priceLineVisible: false, lastValueVisible: false,
      priceFormat: { type: 'price', precision, minMove: 10 ** -precision },
      autoscaleInfoProvider: (base: () => { priceRange: { minValue: number; maxValue: number } | null } | null) => {
        const info = base()
        if (!info?.priceRange) return info
        const all = [info.priceRange.minValue, info.priceRange.maxValue, ...lines.map((l) => l.price)]
        return { ...info, priceRange: { minValue: Math.min(...all), maxValue: Math.max(...all) } }
      },
    })
    series.setData(bars.map((c) => ({ time: c.t as UTCTimestamp, open: c.o, high: c.h, low: c.l, close: c.c })))
    for (const l of lines) series.createPriceLine({ ...l, lineWidth: 1, axisLabelVisible: true })
    createSeriesMarkers(series, fillMarkers(fills, bars, { up, down }))
    chart.timeScale().fitContent()
    return () => chart.remove()
  }, [bars, fills, interval, t.entry, t.exit, t.stop, t.stopFrom, theme])

  return (
    <div
      ref={el}
      role="img"
      aria-label={`${t.symbol} price while the trade was open: average in ${fmtPrice(t.entry)}${t.exit != null ? `, average out ${fmtPrice(t.exit)}` : ''}${t.stop != null ? `, first stop ${fmtPrice(t.stop)}` : ''}. The fills are listed below.`}
      className="h-[280px] w-full md:h-[360px]"
    />
  )
}
