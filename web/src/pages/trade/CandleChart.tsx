import { useEffect, useEffectEvent, useRef, useState, type CSSProperties } from 'react'
import {
  CandlestickSeries,
  ColorType,
  createChart,
  createSeriesMarkers,
  CrosshairMode,
  HistogramSeries,
  LineStyle,
  TickMarkType,
  type AutoscaleInfo,
  type IChartApi,
  type ISeriesApi,
  type ISeriesMarkersPluginApi,
  type LogicalRange,
  type MouseEventParams,
  type Time,
  type UTCTimestamp,
} from 'lightweight-charts'
import { Button } from '../../components/ui/Button'
import { Spinner } from '../../components/ui/Spinner'
import { Tabs } from '../../components/ui/Tabs'
import { api, ApiError } from '../../lib/api'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtCompact, fmtPct } from '../../lib/format'
import { useTheme } from '../../lib/theme'
import type { Asset, Candle, ChartInterval } from '../../lib/types'
import { ChartLayer, type ChartTools, type OpenPanel } from './chart/ChartLayer'
import { eventsByBar, markersOf, type ChartEvent } from './chart/events'
import { indexOfTime } from './chart/geometry'
import { hideKey, type ChartLine } from './chart/levels'
import { COLORS, Overlays, PANE_PX, panesOf } from './chart/overlays'
import { colorCss, ComparePanel, IndicatorPanel, Swatch, ToolButton } from './chart/panels'
import { usePrefs } from './chart/prefs'
import { usePeer } from './chart/usePeer'
import { hasSessions } from './chart/indicators'
import { ChartView } from './chart/view'
import { BAR_SECONDS, foldTick, klineCandle, mergeCandle, pricePrecision, type ChartBars, type Tick } from './util'

export type { ChartLine } from './chart/levels'

const INTERVALS: readonly (ChartInterval | { value: ChartInterval; label: string })[] = ['15m', '1h', '4h', '1d', { value: '1w', label: '1W' }, { value: '1M', label: '1M' }]
const STEP: Record<ChartInterval, number> = { ...BAR_SECONDS, '1w': 604_800, '1M': 2_592_000 } // seconds; a month's bars are spaced by their own times
const AXIS_PX = 27 // the time axis under the panes
type Feed = 'loading' | 'ready' | 'live' | 'delayed' | 'error' | 'polled' | 'paused' | 'stale'

const cssVar = (name: string) =>
  name.startsWith('--') ? getComputedStyle(document.documentElement).getPropertyValue(name).trim() : name
const time = (t: number) => t as UTCTimestamp
const bar = (c: Candle) => ({ time: time(c.t), open: c.o, high: c.h, low: c.l, close: c.c })
const priceNumber = (n: number, precision: number) => n.toLocaleString('en-US', { minimumFractionDigits: precision, maximumFractionDigits: precision })
// Tokens are #rrggbb, so a 2-digit alpha suffix works.
const volBar = (c: Candle, up: string, down: string) => ({ time: time(c.t), value: c.v, color: `${c.c >= c.o ? up : down}4D` })

// Intraday times on the axis and crosshair are in the viewer's zone (the library defaults to UTC). A daily or longer bar
// is a UTC day: in local time January's bar would read "Dec 31" anywhere west of Greenwich.
const HM = { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' } as const
const DAY = { month: 'short', day: 'numeric', year: 'numeric' } as const
const isDayBar = (interval: ChartInterval) => interval === '1d' || interval === '1w' || interval === '1M'
const timeLabels = (interval: ChartInterval) => {
  const daily = isDayBar(interval)
  const show = (t: Time, o: Intl.DateTimeFormatOptions) => new Date((t as number) * 1000).toLocaleString('en-US', daily ? { ...o, timeZone: 'UTC' } : o)
  return {
    timeScale: {
      tickMarkFormatter: (t: Time, type: TickMarkType) =>
        show(t, type === TickMarkType.Year ? { year: 'numeric' } : type === TickMarkType.Month ? { month: 'short' } : type === TickMarkType.DayOfMonth ? { day: 'numeric' } : HM),
    },
    localization: { timeFormatter: (t: Time) => show(t, daily ? DAY : { ...DAY, ...HM }) },
  }
}

type Handles = {
  chart: IChartApi
  candles: ISeriesApi<'Candlestick'>
  volume: ISeriesApi<'Histogram'>
  overlays: Overlays
  view: ChartView
  marks: ISeriesMarkersPluginApi<Time> | null // made with the first event
}

/**
 * Candlestick + volume chart for one symbol. Loads the latest 500 candles, pages older history near the left edge,
 * then follows the live Binance stream (or polls a listing). Refreshes retain history already loaded here.
 */
export function CandleChart({
  symbol,
  pair,
  venue = 'binance',
  interval,
  onInterval,
  lines,
  onPrice,
  tick,
  bars: barsLabel,
  priceScale = 1,
  currency = 'USD',
  tools,
  events,
}: {
  symbol: string
  pair: string
  venue?: Asset['venue']
  interval: ChartInterval
  onInterval: (iv: ChartInterval) => void
  lines: ChartLine[]
  onPrice?: (price: number | null) => void // null: the chart has no current price any more (its reads fail)
  /** A quote fresher than the bars (a real-time source's): it moves the last bar, or opens the next, at its trade time. */
  tick?: Tick | null
  bars?: ChartBars
  /** Listing units per USD for incoming ticks and levels; original candle history comes from the API. */
  priceScale?: number
  currency?: string
  /** The user's levels, drawings and what a tap can do; without it the chart only shows. */
  tools?: ChartTools
  /** Moments to mark on the bars. */
  events?: ChartEvent[]
}) {
  const el = useRef<HTMLDivElement>(null)
  const h = useRef<Handles | null>(null)
  const data = useRef<Candle[]>([])
  const colors = useRef({ up: '', down: '' })
  const levels = useRef<{ price: number; far?: boolean }[]>([]) // price lines the autoscaled range makes room for
  // The quotes folded into the bars since the page opened, oldest first; a reload drops those its bars now cover.
  const ticks = useRef<{ symbol: string; list: Tick[] }>({ symbol, list: [] })
  const { theme } = useTheme()
  const [feed, setFeed] = useState<Feed>('loading')
  const [error, setError] = useState('')
  const [reload, setReload] = useState(0)
  const [dataCurrency, setDataCurrency] = useState(currency)
  const [historyState, setHistoryState] = useState<'ready' | 'loading' | 'end' | 'error'>('ready')
  const [historyError, setHistoryError] = useState('')
  const [historyStart, setHistoryStart] = useState<number | null>(null)
  const requestHistory = useRef<() => void>(() => {})
  const step = useRef(0)
  step.current = STEP[interval]
  const [prefs, setPrefs] = usePrefs(tools?.user ?? null)
  const [host, setHost] = useState<HTMLDivElement | null>(null) // laid over the chart, for the labels and handles
  const [view, setView] = useState<ChartView | null>(null)
  const [panel, setPanel] = useState<OpenPanel>(null)
  const [compare, setCompare] = useState('')
  const peerSymbol = compare === symbol ? '' : compare
  const peer = usePeer(peerSymbol, interval, historyStart)
  const marked = (events ?? []).filter((e) => prefs.fills || (e.kind !== 'buy' && e.kind !== 'sell'))
  const byBar = useRef(new Map<number, ChartEvent[]>())
  const [legend, setLegend] = useState<{ hover: Candle | null; last: Candle | null; precision: number }>({
    hover: null,
    last: null,
    precision: 2,
  })
  const emitPrice = useEffectEvent((p: number | null) => onPrice?.(p))
  const displayScale = currency === 'USD' ? 1 : priceScale
  const displayTick = useEffectEvent((k: Tick) => ({
    ...k,
    // Capture a real quote's listing price so replaying it never applies a later FX rate to an older trade.
    price: currency === 'USD' ? k.price : k.localPrice != null && Number.isFinite(k.localPrice) && k.localPrice > 0 ? k.localPrice : k.price * priceScale,
  }))
  const displayCandle = useEffectEvent((c: Candle) => ({ ...c, o: c.o * displayScale, h: c.h * displayScale, l: c.l * displayScale, c: c.c * displayScale }))

  const formatPrices = useEffectEvent((price: number) => {
    const s = h.current!
    const precision = pricePrecision(price)
    const priceFormat = { type: 'price', precision, minMove: 10 ** -precision } as const
    s.candles.applyOptions({ priceFormat })
    s.overlays.format(priceFormat)
    s.chart.applyOptions({ localization: { priceFormatter: (p: number) => `${priceNumber(p, precision)} ${currency}` } })
    setLegend((l) => l.precision === precision ? l : { ...l, precision })
  })

  // History is retained in the fetched denomination, so native daily bars keep their historical FX basis.
  const paint = useEffectEvent(() => {
    const s = h.current
    if (!s) return
    const { up, down } = colors.current
    const cs = data.current
    formatPrices(cs.at(-1)?.c ?? 0)
    s.candles.setData(cs.map(bar))
    s.volume.setData(cs.map((c) => volBar(c, up, down)))
    s.overlays.paint(prefs, interval, cs)
    mark()
  })

  const mark = useEffectEvent(() => {
    const s = h.current!
    byBar.current = eventsByBar(marked, data.current, STEP[interval])
    if (!s.marks && !byBar.current.size) return
    s.marks ??= createSeriesMarkers<Time>(s.candles, [])
    s.marks.setMarkers(markersOf(byBar.current, data.current, cssVar))
  })

  const update = useEffectEvent((c: Candle) => {
    const s = h.current!
    const { up, down } = colors.current
    formatPrices(c.c)
    s.candles.update(bar(c))
    s.volume.update(volBar(c, up, down))
    s.overlays.update(prefs, interval, data.current)
    setLegend((l) => ({ ...l, last: c }))
  })

  const hover = useEffectEvent((param: MouseEventParams) => {
    const s = h.current!
    const c = param.seriesData.get(s.candles)
    const v = param.seriesData.get(s.volume)
    // Crosshair and retained history already use the selected denomination.
    const candle = c && 'open' in c
      ? { t: param.time as number, o: c.open, h: c.high, l: c.low, c: c.close, v: v && 'value' in v ? v.value : 0 }
      : null
    setLegend((l) => ({ ...l, hover: candle }))
  })

  useEffect(() => {
    const chart = createChart(el.current!, {
      autoSize: true,
      rightPriceScale: { borderVisible: false, scaleMargins: { top: 0.1, bottom: 0.24 } },
      timeScale: { borderVisible: false, timeVisible: true, secondsVisible: false, rightOffset: 6, ...timeLabels(interval).timeScale },
      localization: timeLabels(interval).localization,
      crosshair: { mode: CrosshairMode.Normal },
      grid: { vertLines: { visible: false } },
      handleScroll: { vertTouchDrag: false }, // a vertical swipe on a phone scrolls the page, not the chart
      layout: { panes: { enableResize: false } }, // a swipe across a pane's edge must not resize it
    })
    const candles = chart.addSeries(CandlestickSeries, {
      borderVisible: false,
      autoscaleInfoProvider: (base: () => AutoscaleInfo | null) => {
        const info = base()
        const r = info?.priceRange
        if (!r || !levels.current.length) return info
        const reach = r.maxValue - r.minValue
        // An alert or a liquidation price far away must not flatten the bars: its label waits at the edge instead.
        const all = levels.current.filter((l) => !l.far || (l.price > r.minValue - reach && l.price < r.maxValue + reach)).map((l) => l.price)
        return { ...info, priceRange: { minValue: Math.min(r.minValue, ...all), maxValue: Math.max(r.maxValue, ...all) } }
      },
    })
    const s: Handles = {
      chart,
      candles,
      volume: chart.addSeries(HistogramSeries, {
        priceScaleId: 'volume',
        priceFormat: { type: 'volume' },
        lastValueVisible: false,
        priceLineVisible: false,
      }),
      overlays: new Overlays(chart, cssVar),
      view: new ChartView(chart, candles, () => data.current, () => step.current),
      marks: null,
    }
    chart.priceScale('volume').applyOptions({ scaleMargins: { top: 0.82, bottom: 0 } })
    chart.subscribeCrosshairMove((param) => hover(param))
    h.current = s
    setView(s.view)
    return () => {
      h.current = null
      s.view.dispose()
      chart.remove()
    }
  }, [])

  useEffect(() => {
    const s = h.current!
    const [up, down, muted, border, ink] = ['--up', '--down', '--muted', '--border', '--ink'].map(cssVar)
    colors.current = { up, down }
    s.chart.applyOptions({
      layout: {
        background: { type: ColorType.Solid, color: 'transparent' },
        textColor: muted,
        fontFamily: "'JetBrains Mono', ui-monospace, monospace",
        fontSize: 11,
        panes: { separatorColor: border, separatorHoverColor: border },
      },
      grid: { horzLines: { color: border } },
      crosshair: {
        vertLine: { color: muted, labelBackgroundColor: ink },
        horzLine: { color: muted, labelBackgroundColor: ink },
      },
    })
    s.candles.applyOptions({ upColor: up, downColor: down, wickUpColor: up, wickDownColor: down })
    s.overlays.recolor()
    paint() // volume bars carry their colour per point
  }, [theme, currency])

  useEffect(() => h.current!.chart.applyOptions(timeLabels(interval)), [interval])

  // The indicators on, off or over other lengths.
  const indicators = JSON.stringify({ ...prefs, hidden: null, fills: null })
  const redraw = useEffectEvent(() => {
    const { overlays } = h.current!
    overlays.paint(prefs, interval, data.current)
    overlays.show(prefs)
    setLegend((l) => ({ ...l }))
  })
  useEffect(() => redraw(), [indicators])
  useEffect(() => {
    const { chart, overlays } = h.current!
    const refresh = () => setLegend((l) => ({ ...l }))
    overlays.compare(peer.bars)
    refresh()
    if (!peer.bars) return
    chart.timeScale().subscribeVisibleLogicalRangeChange(refresh) // both changes count from the left edge
    return () => {
      if (h.current) chart.timeScale().unsubscribeVisibleLogicalRangeChange(refresh)
    }
  }, [peer.bars])
  useEffect(() => mark(), [JSON.stringify(marked)]) // eslint-disable-line react-hooks/exhaustive-deps -- keyed on the values, like the levels below

  // Load + live stream for the current symbol/interval.
  useEffect(() => {
    const s = h.current!
    const ctrl = new AbortController()
    let disposed = false
    let loading = false
    let historyLoading = false
    let historyEnded = false
    let historyFailed = false
    let ws: WebSocket | undefined
    let retry = 0
    let retryTimer: ReturnType<typeof setTimeout> | undefined
    let pollTimer: ReturnType<typeof setInterval> | undefined
    let left = 0 // when the page was hidden

    data.current = []
    if (ticks.current.symbol !== symbol) ticks.current = { symbol, list: [] }
    paint()
    setFeed('loading')
    setError('')
    setHistoryState('ready')
    setHistoryError('')
    setHistoryStart(null)
    setLegend((l) => ({ ...l, hover: null, last: null }))

    const loadEarlier = async () => {
      if (disposed || document.hidden || historyLoading || historyEnded || !data.current.length) return
      historyLoading = true
      historyFailed = false
      setHistoryState('loading')
      setHistoryError('')
      const before = data.current[0].t
      try {
        const { candles } = await api.candles(symbol, interval, 500, ctrl.signal, currency === 'USD' ? undefined : 'original', before)
        if (disposed) return
        const first = data.current[0].t
        const unique = new Map<number, Candle>()
        for (const c of candles ?? []) {
          if (c.t > 0 && c.t < before && c.t < first && [c.t, c.o, c.h, c.l, c.c, c.v].every(Number.isFinite)) unique.set(c.t, c)
        }
        const earlier = [...unique.values()].sort((a, b) => a.t - b.t)
        if (!earlier.length) {
          historyEnded = true
          setHistoryState('end')
          return
        }
        // Read the current window and data now: the user and the live feed may have moved while awaiting history.
        const scale = s.chart.timeScale()
        const visible = scale.getVisibleLogicalRange()
        data.current = [...earlier, ...data.current]
        paint()
        if (visible) scale.setVisibleLogicalRange({ from: visible.from + earlier.length, to: visible.to + earlier.length })
        setHistoryStart(data.current[0].t)
        setHistoryState('ready')
      } catch (err) {
        if (disposed) return
        historyFailed = true
        setHistoryState('error')
        setHistoryError(errorMessage(err, 'Could not load earlier candles.'))
      } finally {
        historyLoading = false
      }
    }
    const onRange = (range: LogicalRange | null) => {
      if (range && range.from < 50 && !historyFailed) void loadEarlier()
    }
    requestHistory.current = () => void loadEarlier()
    s.chart.timeScale().subscribeVisibleLogicalRangeChange(onRange)

    const load = async (first: boolean) => {
      if (disposed || loading) return
      loading = true
      try {
        const { candles } = await (currency === 'USD'
          ? api.candles(symbol, interval, 500, ctrl.signal)
          : api.candles(symbol, interval, 500, ctrl.signal, 'original'))
        if (disposed) return
        // The library throws on non-increasing times; keep only strictly increasing bars.
        const cs: Candle[] = []
        for (const c of candles ?? []) if (!cs.length || c.t > cs[cs.length - 1].t) cs.push(c)
        if (!cs.length) throw new ApiError(502, 'upstream', 'No retained candles are available for this instrument.')
        // Quotes newer than the bars' last open time are not in them yet (the bars are delayed): fold them back in.
        const kept = ticks.current.list.filter((k) => k.t >= cs[cs.length - 1].t)
        ticks.current.list = kept
        for (const k of kept) foldTick(cs, displayTick(k), interval)
        const firstTime = cs[0].t
        const lastTime = cs.at(-1)!.t
        // A latest-page refresh must not erase older pages or a live bar that arrived after the snapshot.
        data.current = [...data.current.filter((c) => c.t < firstTime), ...cs, ...data.current.filter((c) => c.t > lastTime)]
        setHistoryStart(data.current[0].t)
        setDataCurrency(currency)
        const last = data.current.at(-1) ?? null
        paint()
        if (first) s.chart.timeScale().setVisibleLogicalRange({ from: cs.length - 120, to: cs.length + 6 })
        setLegend((l) => ({ ...l, last }))
        if (last && venue === 'binance') emitPrice(last.c / displayScale)
      } finally {
        loading = false
      }
    }

    const startPolling = () => {
      setFeed('delayed')
      pollTimer ??= setInterval(() => load(false).catch(() => !disposed && emitPrice(null)), 30_000)
    }

    const connect = () => {
      try {
        ws = new WebSocket(`wss://data-stream.binance.vision/ws/${pair.toLowerCase()}@kline_${interval}`)
      } catch {
        startPolling() // blocked outright (CSP, policy): polling only
        return
      }
      ws.onopen = () => {
        if (retry > 0) load(false).catch(() => {}) // fill bars missed while disconnected
      }
      ws.onmessage = (e) => {
        const raw = typeof e.data === 'string' ? klineCandle(e.data) : null
        const c = raw && displayCandle(raw)
        if (disposed || !c || !mergeCandle(data.current, c)) return
        retry = 0
        clearInterval(pollTimer)
        pollTimer = undefined
        setFeed('live')
        update(c)
        emitPrice(raw!.c)
      }
      ws.onclose = () => {
        if (disposed) return
        startPolling()
        retryTimer = setTimeout(connect, Math.min(30_000, 1000 * 2 ** retry++))
      }
    }

    // A phone that slept keeps a socket that looks open and says nothing: after a minute away, start a new one, which
    // also reads the bars that were missed.
    const wake = () => {
      const away = left ? Date.now() - left : 0
      left = document.hidden ? Date.now() : 0
      if (document.hidden || away < 60_000 || !ws) return
      ws.onclose = ws.onmessage = ws.onopen = null
      ws.close()
      clearTimeout(retryTimer)
      retry = 1
      connect()
    }

    // HIP3 has no Binance stream. Quote marks come from /market/assets;
    // these closes update only the chart. One effect generation owns the
    // request, timer and visibility listener, including late responses.
    const refreshHip3 = async () => {
      if (disposed || document.hidden || loading) return
      try {
        await load(data.current.length === 0)
        if (disposed) return
        setError('')
        setFeed(document.hidden ? 'paused' : 'polled')
      } catch (err) {
        if (disposed) return
        setFeed(data.current.length ? 'stale' : 'error')
        setError(errorMessage(err, 'Could not refresh the chart.'))
      }
    }
    const visibility = () => {
      if (document.hidden) setFeed('paused')
      else void refreshHip3()
    }
    if (venue !== 'binance') { // stock perps and Yahoo quote feeds: polled API candles
      document.addEventListener('visibilitychange', visibility)
      pollTimer = setInterval(() => void refreshHip3(), 30_000)
      if (document.hidden) setFeed('paused')
      else void refreshHip3()
    } else {
      document.addEventListener('visibilitychange', wake)
      load(true)
        .then(() => {
          if (disposed) return
          setFeed('ready')
          connect()
        })
        .catch((err) => {
          if (disposed) return
          emitPrice(null)
          setFeed('error')
          setError(errorMessage(err, 'Could not load the chart.'))
        })
    }

    return () => {
      disposed = true
      ctrl.abort()
      requestHistory.current = () => {}
      s.chart.timeScale().unsubscribeVisibleLogicalRangeChange(onRange)
      clearTimeout(retryTimer)
      clearInterval(pollTimer)
      document.removeEventListener('visibilitychange', visibility)
      document.removeEventListener('visibilitychange', wake)
      if (ws) {
        ws.onclose = ws.onmessage = ws.onopen = null
        ws.close()
      }
    }
  }, [symbol, pair, venue, interval, reload, currency])

  // A new quote: kept for the next reload, and folded into the bars on screen like a socket's kline.
  const foldNew = useEffectEvent((k: Tick) => {
    const kept = ticks.current.list
    const prev = kept.at(-1)
    if (!(k.price > 0) || (prev && (k.t < prev.t || (k.t === prev.t && k.price === prev.price && k.localPrice === prev.localPrice)))) return
    kept.push(k)
    if (kept.length > 2000) kept.splice(0, kept.length - 2000)
    const s = h.current
    if (!s || !foldTick(data.current, displayTick(k), interval)) return
    const c = data.current[data.current.length - 1]
    update(c)
  })
  useEffect(() => {
    if (tick) foldNew(tick)
  }, [tick?.t, tick?.price, tick?.localPrice]) // keyed on the quote's values: a caller may pass a fresh object each render

  // The levels. Keyed on their values so callers can pass a fresh array each render. One that can be dragged has its
  // name on a label of its own (ChartLayer), so the axis carries only its price.
  const drawn = lines.filter((l) => Number.isFinite(l.price) && l.price > 0 && !(l.id && prefs.hidden.includes(hideKey(symbol, l.id))))
  const lineKey = JSON.stringify(drawn.map((l) => [l.price, l.title, l.color, l.dotted, l.drag, l.far]))
  useEffect(() => {
    const s = h.current!
    const valid = drawn
    levels.current = valid.map((l) => ({ price: l.price * priceScale, far: l.far }))
    const made = valid.map((l) =>
      s.candles.createPriceLine({
        price: l.price * priceScale,
        title: tools && l.drag ? '' : l.title,
        color: cssVar(l.color),
        lineWidth: 1,
        lineStyle: l.dotted ? LineStyle.Dotted : LineStyle.Dashed,
        axisLabelVisible: true,
      }),
    )
    return () => {
      levels.current = []
      if (h.current === s) made.forEach((pl) => s.candles.removePriceLine(pl))
    }
  }, [lineKey, theme, priceScale]) // keyed on the values, see above

  const changingCurrency = dataCurrency !== currency
  const shown = changingCurrency ? null : legend.hover ?? legend.last
  const num = (n: number) => priceNumber(n, legend.precision)
  // The bar the legend reads: the one under the crosshair, else the last.
  const index = legend.hover ? indexOfTime(data.current, legend.hover.t, STEP[interval]) : data.current.length - 1
  const value = (key: string) => h.current?.overlays.at(key, index) ?? Number.NaN
  const values = shown
    ? [
        ...prefs.averages.map((a, i) => ({ on: a.on, name: `${a.type} ${a.length}`, color: i ? COLORS.avg1 : COLORS.avg0, text: num(value(`avg${i}`)) })),
        { on: prefs.vwap && hasSessions(interval), name: 'VWAP', color: COLORS.vwap, text: num(value('vwap')) },
        { on: prefs.bollinger.on, name: `BB ${prefs.bollinger.length}`, color: COLORS.boll, text: `${num(value('bollLower'))} – ${num(value('bollUpper'))}` },
      ].filter((v) => v.on && !v.text.includes('NaN'))
    : []
  const panes = panesOf(prefs)
  const paneText = {
    rsi: () => `RSI ${prefs.rsi.length}  ${value('rsi').toFixed(1)}`,
    macd: () => `MACD ${prefs.macd.fast}, ${prefs.macd.slow}, ${prefs.macd.signal}  ${num(value('macd'))} / ${num(value('macdSignal'))}`,
    atr: () => `ATR ${prefs.atr.length}  ${num(value('atr'))}${shown ? ` (${fmtPct((value('atr') / shown.c) * 100)})` : ''}`,
  }
  // The compared symbol's change over what is on screen, as its axis has it.
  const from = Math.max(0, Math.floor(h.current?.chart.timeScale().getVisibleLogicalRange()?.from ?? 0))
  const change = (at: (i: number) => number) => fmtPct((at(index) / at(from) - 1) * 100, { sign: true })

  return (
    <div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 border-b border-border px-3 py-2.5 sm:px-4">
        <Tabs value={interval} onChange={onInterval} items={INTERVALS} size="sm" aria-label="Chart interval" />
        <div className="flex items-center gap-1" role="group" aria-label="Overlays">
          {([0, 1] as const).map((i) => {
            const { on, type, length } = prefs.averages[i]
            return (
              <button
                key={i}
                type="button"
                aria-pressed={on}
                onClick={() => setPrefs({ averages: prefs.averages.map((a, j) => (i === j ? { ...a, on: !on } : a)) as typeof prefs.averages })}
                className={cx(
                  'tap inline-flex h-7 items-center gap-1.5 rounded-md px-2 font-mono text-[11px] tracking-wide transition-colors',
                  on ? 'bg-surface-2 text-text' : 'text-muted hover:bg-surface-2 hover:text-text',
                )}
              >
                <span aria-hidden="true" className={cx('h-0.5 w-3 rounded-full transition-opacity', !on && 'opacity-40')} style={{ background: colorCss(i ? COLORS.avg1 : COLORS.avg0) }} />
                {`${type} ${length}`}
              </button>
            )
          })}
        </div>
        <span className="font-mono text-[10.5px] text-muted" title={`Chart prices in ${currency}`}>{currency}</span>
        <FeedBadge feed={feed} venue={venue} bars={barsLabel} currency={currency} />
      </div>

      {feed === 'stale' && <p role="status" className="px-4 py-2 text-[12px] text-muted">{error} Showing the last measured candles; retrying every 30 seconds.</p>}
      <div
        className="relative h-[calc(320px+var(--panes))] sm:h-[calc(400px+var(--panes))] xl:h-[calc(460px+var(--panes))]"
        style={{ '--panes': `${panes.length * PANE_PX}px` } as CSSProperties}
      >
        {shown && (
          <div data-legend="" className="pointer-events-none absolute top-2 right-24 left-3 z-10 flex flex-wrap gap-x-2.5 font-mono text-[11px] text-muted tabular-nums">
            {(['o', 'h', 'l', 'c'] as const).map((k) => (
              <span key={k} className={k === 'c' ? undefined : 'hidden sm:inline'}>
                {k.toUpperCase()} <span className="text-text">{num(shown[k])}</span>
              </span>
            ))}
            <span className={shown.c >= shown.o ? 'text-up' : 'text-down'}>
              {fmtPct(((shown.c - shown.o) / shown.o) * 100, { sign: true })}
            </span>
            <span className="hidden sm:inline">
              V <span className="text-text">{fmtCompact(shown.v)}</span>
            </span>
            {values.map((v) => (
              <span key={v.name} className="inline-flex items-center gap-1">
                <Swatch color={v.color} /> {v.name} <span className="text-text">{v.text}</span>
              </span>
            ))}
            {peer.bars && Number.isFinite(value('peer')) && (
              <span className="inline-flex items-center gap-1" title="Change since the left edge of the chart">
                {symbol} <span className="text-text">{change((i) => data.current[i]?.c ?? Number.NaN)}</span>
                <Swatch color={COLORS.peer} /> {peerSymbol} <span className="text-text">{change((i) => h.current!.overlays.at('peer', i))}</span>
              </span>
            )}
            {(byBar.current.get(index) ?? []).slice(0, 2).map((e, i) => legend.hover && <span key={i} className="text-text">{e.text}</span>)}
          </div>
        )}
        <div ref={el} className="absolute inset-0" style={{ visibility: changingCurrency ? 'hidden' : undefined }} />
        {shown && panes.map((key, i) => (
          <span
            key={key}
            className="pointer-events-none absolute left-3 z-10 rounded bg-surface/80 px-1 font-mono text-[11px] whitespace-pre text-muted tabular-nums"
            style={{ bottom: AXIS_PX + (panes.length - i) * PANE_PX - 20 }} // the pane's top left corner
          >
            {paneText[key]().replace(/NaN.*/, 'needs more bars')}
          </span>
        ))}
        <div ref={setHost} className="pointer-events-none absolute inset-0 z-10" style={{ visibility: changingCurrency ? 'hidden' : undefined }} />
        {feed === 'loading' && (
          <div className="absolute inset-0 z-20 grid place-items-center bg-surface/70">
            <Spinner className="size-5 text-muted" label={`Loading ${symbol} ${interval} candles`} />
          </div>
        )}
        {feed === 'error' && (
          <div role="alert" className="absolute inset-0 z-20 grid place-items-center bg-surface/90 px-6 text-center">
            <div>
              <p className="font-display text-lg text-text">The chart didn't load.</p>
              <p className="mt-1 max-w-xs text-sm text-muted">{error}</p>
              <Button variant="secondary" size="sm" className="mt-4" onClick={() => setReload((n) => n + 1)}>
                Try again
              </Button>
            </div>
          </div>
        )}
      </div>
      <div role="group" aria-label="Chart tools" className="flex items-center gap-1 overflow-x-auto border-t border-border px-2 py-1 sm:px-3">
        {([...(tools ? ['levels', 'draw'] as const : []), 'indicators', 'compare'] as const).map((p) => (
          <ToolButton key={p} aria-expanded={panel === p} onClick={() => setPanel(panel === p ? null : p)} className={cx(panel === p && 'bg-surface-2 text-text ring-1 ring-border')}>
            {p === 'levels' && drawn.length > 0 ? `Levels ${drawn.length}` : p[0].toUpperCase() + p.slice(1)}
          </ToolButton>
        ))}
      </div>
      {tools && host && view && !changingCurrency && (
        <ChartLayer
          key={symbol}
          view={view}
          host={host}
          symbol={symbol}
          currency={currency}
          priceScale={priceScale}
          prefs={prefs}
          onPrefs={setPrefs}
          tools={tools}
          panel={panel}
          onPanel={setPanel}
          css={cssVar}
          theme={theme}
          notesAt={(i) => (byBar.current.get(i) ?? []).map((e) => e.text)}
        />
      )}
      {panel === 'indicators' && <IndicatorPanel prefs={prefs} onChange={setPrefs} interval={interval} />}
      {panel === 'compare' && <ComparePanel symbol={symbol} value={peerSymbol} onChange={setCompare} error={peer.error} />}
      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border px-3 py-2 sm:px-4">
        <span aria-live="polite" className="text-[11.5px] text-muted">
          {historyState === 'error' ? historyError : historyState === 'end' ? 'No earlier candles available from this feed.' : historyStart != null ? `History from ${new Date(historyStart * 1000).toLocaleDateString('en-US', isDayBar(interval) ? { ...DAY, timeZone: 'UTC' } : DAY)} · Pan left for more` : 'Earlier history loads as you pan left.'}
        </span>
        <Button variant="secondary" size="sm" disabled={historyState === 'loading' || historyState === 'end' || historyStart == null || changingCurrency} onClick={() => requestHistory.current()}>
          {historyState === 'loading' ? 'Loading earlier…' : historyState === 'error' ? 'Try loading earlier again' : 'Load earlier'}
        </Button>
      </div>
    </div>
  )
}

function FeedBadge({ feed, venue, bars, currency }: { feed: Feed; venue: string; bars?: ChartBars; currency: string }) {
  // A quote feed's bars say whose they are and how delayed, and what moves the last one; paused and stale still say so.
  if (bars && (feed === 'polled' || feed === 'loading' || feed === 'ready'))
    return (
      <span className="ml-auto flex flex-col items-end font-mono text-[10.5px] tracking-[0.12em] text-muted uppercase sm:flex-row sm:gap-1.5" title={bars.title.replace(/\bUSD\b/g, currency)}>
        <span>{bars.bars}</span>
        {bars.last && (
          <>
            <span aria-hidden="true" className="hidden sm:inline">
              ·
            </span>
            <span>{bars.last}</span>
          </>
        )}
      </span>
    )
  if (feed === 'polled' || feed === 'paused' || feed === 'stale')
    return <span className="ml-auto font-mono text-[10.5px] tracking-[0.12em] text-muted uppercase" title={venue === 'yahoo' ? `Yahoo candles in ${currency}; the candle close can differ from the latest (delayed) quote` : `${venue === 'popdex' ? 'PopDEX' : venue === 'binance-futures' ? 'Binance' : 'Hyperliquid'} venue candles in ${currency}; the candle close is distinct from the live order mark`}>{feed === 'polled' ? 'Polled · 30s' : feed === 'paused' ? 'Paused' : 'Stale · retrying'}</span>
  if (feed === 'live')
    return (
      <span className="ml-auto inline-flex items-center gap-1.5 font-mono text-[10.5px] tracking-[0.12em] text-muted uppercase">
        <span className="relative flex size-1.5">
          <span className="absolute inline-flex size-full animate-ping rounded-full bg-up opacity-60" />
          <span className="relative inline-flex size-1.5 rounded-full bg-up" />
        </span>
        Live
      </span>
    )
  if (feed === 'delayed')
    return (
      <span className="ml-auto font-mono text-[10.5px] tracking-[0.12em] text-muted uppercase" title="Live stream unavailable; refreshing every 30 seconds">
        Delayed · 30s
      </span>
    )
  return <span className="ml-auto" />
}
