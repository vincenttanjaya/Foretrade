// The chart as the tools on top of it see it: where a time and a price are on screen, a call on every redraw, and the
// canvas layer that paints drawings. One per chart; CandleChart makes it, ChartLayer uses it.
import { LineStyle, type IChartApi, type IPriceLine, type IPrimitivePaneRenderer, type ISeriesApi, type ISeriesPrimitive, type Logical, type MouseEventParams, type Time } from 'lightweight-charts'
import type { Drawing, DrawingPoint } from '../../../lib/chartnotes'
import type { Candle } from '../../../lib/types'
import { FIB_ORDER, fibLevels, indexOfTime, roomFor, timeOfIndex, type Px, type Shape } from './geometry'

type Target = Parameters<IPrimitivePaneRenderer['draw']>[0]

/** What the canvas layer shows, besides what the library draws. Colours are resolved (#rrggbb). */
export type Scene = {
  drawings: Drawing[]
  selected: string | null
  draft: Drawing | null // being drawn or dragged; it stands in for the saved one with its id
  measure: DrawingPoint[] | null
  colors: Record<Drawing['color'], string>
  ink: string
  surface: string
  up: string
  down: string
  label: (price: number) => string
}

const FONT = "11px 'JetBrains Mono', ui-monospace, monospace"
const LINE_H = 15
const NOTE_CHARS = 28 // a note wraps at about this many characters

/** A note's words in lines of at most NOTE_CHARS; a longer word is cut. */
export function wrapNote(text: string) {
  const lines: string[] = []
  for (const word of text.split(/\s+/).flatMap((w) => w.match(new RegExp(`.{1,${NOTE_CHARS}}`, 'gu')) ?? [])) {
    const last = lines.at(-1)
    if (last != null && last.length + word.length < NOTE_CHARS) lines[lines.length - 1] = `${last} ${word}`
    else lines.push(word)
  }
  return lines
}
// The mono font's advance is 0.6 em: 6.6 px at 11 px. Measuring text needs a canvas, and the hit test must agree with it.
const noteBox = (text: string) => {
  const lines = wrapNote(text)
  return { w: Math.max(...lines.map((l) => [...l].length), 1) * 6.6 + 12, h: lines.length * LINE_H + 8 }
}

export class ChartView {
  scene: Scene | null = null
  private readonly listeners = new Set<() => void>()
  private requestUpdate = () => {}
  private guideLine: IPriceLine | null = null
  private gone = false

  constructor(
    readonly chart: IChartApi,
    readonly series: ISeriesApi<'Candlestick'>,
    readonly bars: () => Candle[],
    readonly step: () => number, // the interval in seconds, for a chart with a single bar
  ) {
    const renderer: IPrimitivePaneRenderer = {
      draw: (target) => {
        this.paint(target)
        this.listeners.forEach((f) => f()) // the scales are settled here, so labels in HTML land on this frame's prices
      },
    }
    const views = [{ zOrder: () => 'normal' as const, renderer: () => renderer }]
    const layer: ISeriesPrimitive<Time> = { attached: (p) => (this.requestUpdate = p.requestUpdate), detached: () => (this.requestUpdate = () => {}), paneViews: () => views }
    series.attachPrimitive(layer)
  }
  /** The chart is being removed: what still holds this view must leave the library alone. */
  dispose() {
    this.gone = true
    this.listeners.clear()
  }

  /** Calls `f` after every redraw of the price pane. */
  onDraw(f: () => void) {
    this.listeners.add(f)
    return () => void this.listeners.delete(f)
  }
  /** Calls `f` for a click or a tap on the chart, not for a pan or a pinch. */
  onTap(f: (e: MouseEventParams<Time>) => void) {
    this.chart.subscribeClick(f)
    return () => {
      if (!this.gone) this.chart.unsubscribeClick(f)
    }
  }
  show(scene: Scene) {
    this.scene = scene
    this.requestUpdate()
  }

  /** The solid line that follows a drag, while the level itself stays where it is; null removes it. */
  guide(price: number | null, color = '') {
    if (this.gone) return
    if (price == null) {
      if (this.guideLine) this.series.removePriceLine(this.guideLine)
      this.guideLine = null
    } else if (this.guideLine) this.guideLine.applyOptions({ price, color })
    else this.guideLine = this.series.createPriceLine({ price, color, lineWidth: 2, lineStyle: LineStyle.Solid, axisLabelVisible: true, title: '' })
  }

  width = () => this.chart.timeScale().width()
  height = () => this.chart.panes()[0]?.getHeight() ?? 0
  y = (price: number) => this.series.priceToCoordinate(price) as number | null
  price = (y: number) => this.series.coordinateToPrice(y) as number | null
  private column() {
    const scale = this.chart.timeScale()
    const zero = scale.logicalToCoordinate(0 as Logical)
    const one = scale.logicalToCoordinate(1 as Logical)
    return zero == null || one == null || one === zero ? null : { zero: zero as number, width: one - zero }
  }
  x(t: number) {
    const c = this.column()
    return c ? c.zero + indexOfTime(this.bars(), t, this.step()) * c.width : Number.NaN
  }
  /** The bar position under `x`, and its time. */
  at(x: number) {
    const c = this.column()
    const index = c ? Math.round((x - c.zero) / c.width) : Number.NaN
    return { index, t: timeOfIndex(this.bars(), index, this.step()), bar: this.bars()[index] as Candle | undefined }
  }
  px = (p: DrawingPoint): Px => ({ x: this.x(p.t), y: this.y(p.price) ?? Number.NaN })

  shape = (d: Drawing): Shape => {
    const points = d.points.map(this.px)
    if (d.kind === 'text') return { kind: 'text', points, box: noteBox(d.text) }
    if (d.kind === 'fib') return { kind: 'fib', points, rows: fibLevels(d.points[0].price, d.points[1].price).map((l) => this.y(l.price) ?? Number.NaN) }
    return { kind: d.kind, points }
  }

  private paint(target: Target) {
    const s = this.scene
    if (!s) return
    target.useMediaCoordinateSpace(({ context: c, mediaSize: { width } }) => {
      c.save()
      c.font = FONT
      c.textBaseline = 'middle'
      for (const d of s.drawings) if (d.id !== s.draft?.id) this.draw(c, d, s, width, d.id === s.selected)
      if (s.draft) this.draw(c, s.draft, s, width, true)
      if (s.measure?.length === 2) this.drawMeasure(c, s.measure, s)
      c.restore()
    })
  }

  private draw(c: CanvasRenderingContext2D, d: Drawing, s: Scene, width: number, strong: boolean) {
    const [a, b] = d.points.map(this.px)
    if (!a || !Number.isFinite(a.x + a.y)) return
    const color = s.colors[d.color]
    c.strokeStyle = color
    c.fillStyle = color
    c.lineWidth = strong ? 2 : 1.25
    const line = (x1: number, y1: number, x2: number, y2: number) => {
      c.beginPath()
      c.moveTo(x1, y1)
      c.lineTo(x2, y2)
      c.stroke()
    }
    /** Text on a chip of the surface colour, so it reads over candles. */
    const tag = (text: string, x: number, y: number) => {
      c.globalAlpha = 0.85
      c.fillStyle = s.surface
      c.fillRect(x, y - 7, c.measureText(text).width + 6, 14)
      c.globalAlpha = 1
      c.fillStyle = s.ink
      c.fillText(text, x + 3, y + 0.5)
    }
    if (d.kind === 'hline') {
      line(0, a.y, width, a.y)
      tag(s.label(d.points[0].price), Math.max(0, width - 92), a.y - 9)
      return
    }
    if (d.kind === 'text') {
      const lines = wrapNote(d.text)
      const { w, h } = noteBox(d.text)
      c.fillStyle = s.surface
      c.fillRect(a.x, a.y - h, w, h)
      c.strokeRect(a.x + 0.5, a.y - h + 0.5, w - 1, h - 1)
      c.fillStyle = s.ink
      lines.forEach((l, i) => c.fillText(l, a.x + 6, a.y - h + 4 + LINE_H * (i + 0.5)))
      return
    }
    if (!b || !Number.isFinite(b.x + b.y)) return
    if (d.kind === 'trend') {
      line(a.x, a.y, b.x, b.y)
      // On to the right edge, dotted: where the price would meet the line next.
      const [from, to] = a.x <= b.x ? [a, b] : [b, a]
      if (to.x > from.x && to.x < width) {
        c.globalAlpha = 0.6
        c.setLineDash([3, 4])
        line(to.x, to.y, width, to.y + ((to.y - from.y) / (to.x - from.x)) * (width - to.x))
        c.setLineDash([])
        c.globalAlpha = 1
      }
      return
    }
    const x = Math.min(a.x, b.x)
    if (d.kind === 'zone') {
      const y = Math.min(a.y, b.y)
      const w = Math.abs(a.x - b.x)
      const h = Math.abs(a.y - b.y)
      c.globalAlpha = 0.14
      c.fillRect(x, y, w, h)
      c.globalAlpha = 1
      c.strokeRect(x, y, w, h)
      return
    }
    c.setLineDash([3, 4])
    line(a.x, a.y, b.x, b.y)
    c.setLineDash([])
    const levels = fibLevels(d.points[0].price, d.points[1].price)
    const rows = levels.map((l) => this.y(l.price) ?? Number.NaN)
    const labelled = roomFor(rows, 14, FIB_ORDER)
    for (const [i, { r, price }] of levels.entries()) {
      const y = rows[i]
      if (!Number.isFinite(y)) continue
      c.strokeStyle = color
      c.globalAlpha = r === 0 || r === 1 || r === 0.5 || r === 0.618 ? 1 : 0.6
      line(x, y, width, y)
      c.globalAlpha = 1
      if (labelled.has(i)) tag(`${+(r * 100).toFixed(1)}%  ${s.label(price)}`, Math.max(x, 0) + 2, y - 8)
    }
  }

  private drawMeasure(c: CanvasRenderingContext2D, points: DrawingPoint[], s: Scene) {
    const [a, b] = points.map(this.px)
    if (!Number.isFinite(a.x + a.y + b.x + b.y)) return
    const color = points[1].price >= points[0].price ? s.up : s.down
    c.fillStyle = color
    c.strokeStyle = color
    c.globalAlpha = 0.13
    c.fillRect(Math.min(a.x, b.x), Math.min(a.y, b.y), Math.abs(a.x - b.x), Math.abs(a.y - b.y))
    c.globalAlpha = 1
    c.lineWidth = 1.5
    c.beginPath()
    c.moveTo(b.x, a.y)
    c.lineTo(b.x, b.y)
    const head = b.y < a.y ? 5 : -5
    c.moveTo(b.x - 4, b.y + head)
    c.lineTo(b.x, b.y)
    c.lineTo(b.x + 4, b.y + head)
    c.stroke()
  }
}
