// What a trader does on the chart itself: their levels as labels that can be moved, the menu at a tapped price, and
// drawings. The chart library draws the bars; the labels and handles here are HTML laid over it, put back in place after
// every redraw without a React render.
import { useEffect, useEffectEvent, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type PointerEvent as ReactPointerEvent, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import type { MouseEventParams, Time } from 'lightweight-charts'
import { useToast } from '../../../components/toast'
import { Button } from '../../../components/ui/Button'
import { IconBell, IconEye, IconEyeOff, IconTrash, IconX } from '../../../components/ui/icons'
import { Input } from '../../../components/ui/Input'
import { api } from '../../../lib/api'
import { alertsChanged, MAX_NOTE, moveAlert, type Drawing, type DrawingColor, type DrawingKind, type DrawingPoint } from '../../../lib/chartnotes'
import { cx } from '../../../lib/cx'
import { errorMessage } from '../../../lib/errors'
import { fmtPct } from '../../../lib/format'
import { usePortfolio } from '../../../lib/portfolio'
import { uuid } from '../../../lib/retryId'
import type { Side as OrderSide } from '../../../lib/types'
import { fmtIn } from '../../automations/pipeline'
import { roundPrice } from '../util'
import { hit, indexOfTime, measure, placeChips, priceAtDrag, snapPrice, spanText, type Px } from './geometry'
import { effectOf, hideKey, question, rankOf, type Effect, type Holdings, type Level } from './levels'
import { Panel, Swatch, tap, ToolButton } from './panels'
import type { Prefs } from './prefs'
import { useDrawings } from './useDrawings'
import type { ChartView } from './view'

export type TicketPatch = { side?: OrderSide; stop?: string; take?: string; limit?: string }
/** What turns the chart from a picture into the trading surface; without it the chart only shows. */
export type ChartTools = {
  user: string | null
  holdings: Holdings
  levels: Level[]
  /** Changes the ticket; `show` brings it into view. */
  onTicket: (patch: TicketPatch, show?: boolean) => void
}
export type OpenPanel = 'levels' | 'draw' | 'indicators' | 'compare' | null

const CHIP_GAP = 24 // px between label centres
const CHIPS_TOP = 26 // the first label's centre
const HANDLE = 44
const NUDGE = 0.001
const DRAG_PX = 3 // a mouse moves this far before a press on a label is a drag

const KINDS: { kind: DrawingKind | 'measure'; label: string; how: string; icon: string }[] = [
  { kind: 'hline', label: 'Line', how: 'Tap the price for the line.', icon: 'M3 12h18' },
  { kind: 'trend', label: 'Trend', how: 'Tap two points, or drag between them.', icon: 'M4 18 20 6M4 18h.01M20 6h.01' },
  { kind: 'zone', label: 'Zone', how: 'Tap two corners, or drag between them.', icon: 'M4 7h16v10H4z' },
  { kind: 'fib', label: 'Fibonacci', how: 'Tap where the move began, then where it ended.', icon: 'M4 5h16M4 10h16M4 14h16M4 19h16' },
  { kind: 'text', label: 'Note', how: 'Tap where the note goes.', icon: 'M5 6h14M12 6v13' },
  { kind: 'measure', label: 'Measure', how: 'Tap two points, or drag between them.', icon: 'M7 4v16M7 4 4 7M7 4l3 3M7 20l-3-3M7 20l3-3M14 8h6M14 12h4M14 16h6' },
]
const nameOf = (kind: DrawingKind) => ({ hline: 'Line', trend: 'Trend line', zone: 'Zone', fib: 'Fibonacci', text: 'Note' })[kind]
export const DRAWING_COLORS: Record<DrawingColor, string> = { blue: '#3B6FD8', gold: '--accent', green: '--up', red: '--down', gray: '--muted' }

const coarse = () => typeof matchMedia === 'function' && matchMedia('(pointer: coarse)').matches
const editable = (t: EventTarget | null) => t instanceof HTMLElement && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))
const pctText = (x: number | null) => (x == null ? '' : fmtPct(x, { sign: true }))

type TicketLevel = 'ticket-stop' | 'ticket-target' | 'ticket-entry'
type Pick = { id: string; price: number | null; removing?: boolean } // price in the chart's currency; null: not moved
type Menu = { x: number; y: number; price: number; index: number }

export function ChartLayer({
  view, host, symbol, currency, priceScale, prefs, onPrefs, tools, panel, onPanel, css, theme, notesAt,
}: {
  view: ChartView
  host: HTMLElement // laid over the chart; takes no taps itself
  symbol: string
  currency: string
  priceScale: number // the chart's currency per USD
  prefs: Prefs
  onPrefs: (p: Partial<Prefs>) => void
  tools: ChartTools
  panel: OpenPanel
  onPanel: (p: OpenPanel) => void
  css: (name: string) => string
  theme: string
  notesAt: (index: number) => string[] // what happened at a bar
}) {
  const { holdings: base, levels, onTicket } = tools
  const { setPortfolio, refresh } = usePortfolio()
  const { toast } = useToast()
  const show = (p: number) => fmtIn(p, currency)
  const holdings: Holdings = { ...base, show: (usd) => show(usd * priceScale) }
  const [pick, setPick] = useState<Pick | null>(null)
  const [dragging, setDragging] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [menu, setMenu] = useState<Menu | null>(null)
  const [more, setMore] = useState(0)

  // ---- Levels
  const keyOf = (l: Level) => hideKey(symbol, l.id)
  const isHidden = (l: Level) => prefs.hidden.includes(keyOf(l))
  const toggleHidden = (l: Level) => onPrefs({ hidden: isHidden(l) ? prefs.hidden.filter((x) => x !== keyOf(l)) : [...prefs.hidden, keyOf(l)].slice(-60) })
  const chips = levels.filter((l) => l.drag && Number.isFinite(l.price) && !isHidden(l))
  const level = pick && levels.find((l) => l.id === pick.id)
  const isTicket = level?.kind?.startsWith('ticket') ?? false
  const at = pick?.price ?? (level && Number.isFinite(level.price) ? level.price * priceScale : null)
  const effect = level && at != null ? effectOf(level, usdAt(at), holdings) : null

  function usdAt(p: number) {
    return currency === 'USD' ? p : p / priceScale
  }
  function choose(next: Pick | null) {
    setPick(next)
    setError('')
    setMenu(null)
    if (next) select(null)
  }
  const drop = () => {
    choose(null)
    setDragging(false)
  }

  /** Puts a level of the ticket where it was dropped; no question, as nothing is placed. */
  function putTicket(l: TicketLevel, price: number | null) {
    const text = price == null ? '' : String(roundPrice(usdAt(price)))
    onTicket(l === 'ticket-stop' ? { stop: text } : l === 'ticket-target' ? { take: text } : { limit: text })
  }

  async function act(work: () => Promise<string>) {
    setBusy(true)
    setError('')
    try {
      toast(await work())
      drop()
    } catch (err) {
      // Refused (a trailing stop holds it, a rule of the user's, a price it passed): the line goes back to what is saved.
      setPick((p) => p && { id: p.id, price: null })
      setError(errorMessage(err, 'No answer from the server. Check the level here before you try again.'))
      void refresh()
      alertsChanged()
    } finally {
      setBusy(false)
    }
  }
  /** A price of the chart in an alert's own currency. */
  const inAlerts = (p: number, own: string | null | undefined) =>
    !own || own === 'USD' ? roundPrice(usdAt(p)) : own === currency ? p : roundPrice(usdAt(p) / (base.local?.currency === own ? base.local.fx : Number.NaN))

  const confirm = () =>
    level && at != null && act(async () => {
      if (level.alert) {
        await moveAlert(level.alert.id, inAlerts(at, level.alert.currency))
        alertsChanged()
        return `${level.kind === 'order' ? `Limit ${level.alert.action}` : 'Alert'} moved to ${show(at)}`
      }
      const name = level.kind === 'stop' ? 'stopLoss' : 'takeProfit'
      const { portfolio } = await api.setProtection(symbol, { [name]: roundPrice(usdAt(at)) })
      setPortfolio(portfolio)
      return `${level.title} ${Number.isFinite(level.price) ? 'moved to' : 'set at'} ${show(at)} (paper)`
    })
  const remove = () =>
    level && act(async () => {
      if (level.alert) {
        await api.cancelAlert(level.alert.id)
        alertsChanged()
        return level.kind === 'order' ? `Limit ${level.alert.action} cancelled` : 'Alert deleted'
      }
      const { portfolio } = await api.setProtection(symbol, { [level.kind === 'stop' ? 'stopLoss' : 'takeProfit']: null })
      setPortfolio(portfolio)
      return `${level.title} removed (paper)`
    })
  const alertAt = (p: number) =>
    act(async () => {
      const own = base.local?.currency
      const now = (base.price ?? 0) * priceScale
      await api.createAlert({ symbol, op: p > now ? 'above' : 'below', price: inAlerts(p, own), ...(own && own !== 'USD' && { currency: own }) })
      alertsChanged()
      return `Alert set at ${show(p)}`
    })

  // Dragging a label (mouse) or the handle (any pointer). The line under the finger keeps its distance from it.
  const drag = useRef<{ id: string; grab: number; from: number; start: number | null; price: number | null } | null>(null) // price: null until it moves
  const swallowClick = useRef(false) // the click that ends a drag
  function grab(e: ReactPointerEvent<HTMLElement>, l: Level) {
    if (e.button !== 0 || busy) return
    const price = pick?.id === l.id ? at : l.price * priceScale
    if (price == null) return
    e.currentTarget.setPointerCapture?.(e.pointerId)
    const y = e.clientY - host.getBoundingClientRect().top
    const line = Math.min(Math.max(view.y(price) ?? y, 0), view.height())
    drag.current = { id: l.id, grab: y - line, from: y, start: pick?.id === l.id ? pick.price : null, price: null }
  }
  function pull(e: ReactPointerEvent<HTMLElement>) {
    const d = drag.current
    if (!d) return
    const y = e.clientY - host.getBoundingClientRect().top
    if (d.price == null && Math.abs(y - d.from) < DRAG_PX) return
    const price = priceAtDrag(view.price, y, d.grab, view.height(), roundPrice)
    if (price == null) return
    if (d.price == null) {
      setDragging(true)
      setMenu(null)
      select(null)
      setError('')
    }
    d.price = price
    setPick({ id: d.id, price })
  }
  function release(e: ReactPointerEvent<HTMLElement>, cancelled = false) {
    const d = drag.current
    drag.current = null
    if (d?.price == null) return
    swallowClick.current = e.type === 'pointerup'
    setDragging(false)
    if (cancelled) return setPick({ id: d.id, price: d.start })
    const l = levels.find((x) => x.id === d.id)
    if (l?.kind?.startsWith('ticket')) {
      putTicket(l.kind as TicketLevel, d.price)
      setPick({ id: d.id, price: null })
    }
  }
  /** A typed or nudged price. */
  function setAt(price: number) {
    if (!level || !(price > 0)) return
    if (isTicket) putTicket(level.kind as TicketLevel, price)
    setPick({ id: level.id, price: isTicket ? null : price })
    setError('')
  }
  const nudge = (by: number) => {
    if (at == null) return
    const next = roundPrice(at * (1 + by))
    setAt(next === at ? roundPrice(at + Math.sign(by) * 10 ** -(String(at).split('.')[1]?.length ?? 0)) : next)
  }

  const guided = pick?.price != null && level ? pick.price : null
  const guideColor = level ? css(level.color) : ''
  useEffect(() => view.guide(guided, guideColor), [view, guided, guideColor])
  useEffect(() => () => view.guide(null), [view])

  // ---- Drawings
  const { list, error: drawingsError, retry, change, undo, canUndo } = useDrawings(symbol)
  const shown = useMemo(() => list.filter((d) => d.currency === currency), [list, currency])
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [tool, setTool] = useState<DrawingKind | 'measure' | null>(null)
  const [first, setFirst] = useState<DrawingPoint | null>(null)
  const [draft, setDraft] = useState<Drawing | null>(null) // being drawn, or an anchor of it being dragged
  const [measured, setMeasured] = useState<DrawingPoint[] | null>(null)
  const [note, setNote] = useState<{ point: DrawingPoint; text: string } | null>(null)
  const [color, setColor] = useState<DrawingColor>('blue')
  const selected = shown.find((d) => d.id === selectedId) ?? null
  function select(id: string | null) {
    setSelectedId(id)
    setDraft(null)
    if (id) {
      setPick(null)
      setMeasured(null)
      setNote(null)
    }
  }
  function start(kind: DrawingKind | 'measure' | null) {
    choose(null)
    select(null)
    setTool(kind)
    setFirst(null)
    setMeasured(null)
    setNote(null)
  }
  const make = (kind: DrawingKind, points: DrawingPoint[], text = ''): Drawing => ({ id: uuid(), symbol, kind, points, currency, color, text })
  const add = (d: Drawing) => {
    change(null, d)
    select(d.id)
  }

  const colors = useMemo(() => Object.fromEntries(Object.entries(DRAWING_COLORS).map(([k, v]) => [k, css(v)])) as Record<DrawingColor, string>, [css, theme]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    view.show({
      drawings: shown, selected: selectedId, draft, measure: measured, colors,
      ink: css('--text'), surface: css('--surface'), up: css('--up'), down: css('--down'),
      label: (p) => fmtIn(p, currency),
    })
  }, [view, shown, selectedId, draft, measured, colors, css, currency])

  /** The bar and price under a pointer, the price pulled to the bar's open, high, low or close when that is near. */
  function pointAt(e: { clientX: number; clientY: number }): DrawingPoint | null {
    const box = host.getBoundingClientRect()
    const y = Math.min(Math.max(e.clientY - box.top, 0), view.height())
    const { t, bar } = view.at(e.clientX - box.left)
    const raw = view.price(y)
    const near = view.price(y + 9)
    if (raw == null || !(raw > 0) || !(t > 0)) return null
    return { t, price: roundPrice(snapPrice(bar, raw, near == null ? 0 : Math.abs(raw - near))) }
  }
  const press = useRef<{ x: number; y: number; fresh: boolean } | null>(null)
  function sketch(to: DrawingPoint, from = first) {
    if (!tool) return
    const points = from ? [from, to] : [to]
    if (tool === 'measure') return setMeasured(points.length === 2 ? points : null)
    if (points.length === 2 || tool === 'hline') setDraft({ ...make(tool, points), id: 'draft' })
  }
  function finish(points: DrawingPoint[]) {
    const kind = tool
    setTool(null)
    setFirst(null)
    setDraft(null)
    if (kind === 'measure') setMeasured(points)
    else if (kind === 'text') setNote({ point: points[0], text: '' })
    else if (kind) add(make(kind, points))
  }
  const single = tool === 'hline' || tool === 'text'
  const place = {
    onPointerDown(e: ReactPointerEvent<HTMLElement>) {
      const p = e.button === 0 ? pointAt(e) : null
      if (!p) return
      e.currentTarget.setPointerCapture?.(e.pointerId)
      press.current = { x: e.clientX, y: e.clientY, fresh: !first && !single }
      if (press.current.fresh) setFirst(p)
      sketch(p, first)
    },
    onPointerMove(e: ReactPointerEvent<HTMLElement>) {
      const p = pointAt(e)
      if (p && (press.current || first)) sketch(p)
    },
    onPointerUp(e: ReactPointerEvent<HTMLElement>) {
      const from = press.current
      const p = pointAt(e)
      press.current = null
      if (!from || !p) return
      if (single) return finish([p])
      const apart = Math.hypot(e.clientX - from.x, e.clientY - from.y) > 10
      if (from.fresh && !apart) return // the first of two taps
      if (first && (p.t !== first.t || p.price !== first.price)) finish([first, p])
    },
    onPointerCancel() {
      press.current = null
      setFirst(null)
      setDraft(null)
      setMeasured(null)
    },
  }

  // An anchor of the selected drawing, dragged.
  const anchor = useRef<{ i: number; to: Drawing | null } | null>(null)
  const anchors = (d: Drawing, i: number) => ({
    onPointerDown(e: ReactPointerEvent<HTMLElement>) {
      if (e.button !== 0) return
      e.currentTarget.setPointerCapture?.(e.pointerId)
      anchor.current = { i, to: null }
    },
    onPointerMove(e: ReactPointerEvent<HTMLElement>) {
      const held = anchor.current
      const p = held?.i === i ? pointAt(e) : null
      if (p) setDraft((held!.to = { ...d, points: d.points.map((q, j) => (j === i ? p : q)) }))
    },
    onPointerUp() {
      const to = anchor.current?.to
      if (to) change(d, to)
      anchor.current = null
      setDraft(null)
    },
    onPointerCancel() {
      anchor.current = null
      setDraft(null)
    },
  })

  // ---- A tap on the chart: a drawing under it, else a menu for its price.
  const onTap = useEffectEvent((e: MouseEventParams<Time>) => {
    if (!e.point || (e.paneIndex ?? 0) !== 0 || tool || dragging || !view.bars().length) return
    const found = hit(e.point as Px, shown.map(view.shape), view.width(), coarse() ? 16 : 6)
    if (found >= 0) {
      choose(null)
      return select(shown[found].id)
    }
    if (menu || selected || pick || measured) {
      choose(null)
      setMeasured(null)
      return select(null)
    }
    const price = view.price(e.point.y)
    if (price == null || !(price > 0)) return
    setMenu({ x: e.point.x, y: e.point.y, price: roundPrice(price), index: view.at(e.point.x).index })
  })
  useEffect(() => view.onTap((e) => onTap(e)), [view])

  const keys = useEffectEvent((e: KeyboardEvent) => {
    if (e.key === 'Escape') {
      if (dragging) {
        drag.current = null
        setDragging(false)
      }
      if (tool) return start(null)
      if (pick || menu || measured) {
        setMeasured(null)
        return choose(null)
      }
      return select(null)
    }
    if (editable(e.target)) return
    if ((e.metaKey || e.ctrlKey) && !e.shiftKey && e.key.toLowerCase() === 'z' && canUndo) {
      e.preventDefault()
      undo()
    } else if ((e.key === 'Delete' || e.key === 'Backspace') && selected) {
      e.preventDefault()
      deleteDrawing(selected)
    }
  })
  useEffect(() => {
    const f = (e: KeyboardEvent) => keys(e)
    document.addEventListener('keydown', f)
    return () => document.removeEventListener('keydown', f)
  }, [])

  function deleteDrawing(d: Drawing) {
    change(d, null)
    select(null)
    onPanel('draw') // where Undo is
  }

  // ---- Putting the HTML on its prices, after every redraw of the chart and every render here.
  const nodes = useRef(new Map<string, HTMLElement>())
  const node = (id: string) => (el: HTMLElement | null) => {
    if (el) nodes.current.set(id, el)
    else nodes.current.delete(id)
  }
  const active = draft ?? selected
  const top = useRef(CHIPS_TOP) // under the chart's legend, which wraps on a phone once indicators are on
  const position = useEffectEvent(() => {
    const height = view.height()
    const rows = chips.flatMap((l) => {
      const y = view.y(l.price * priceScale)
      return y == null ? [] : [{ id: l.id, y, rank: l.id === pick?.id ? -1 : rankOf(l, base.price) }]
    })
    const { placed, more: left } = placeChips(rows, CHIP_GAP, top.current, height)
    if (left !== more) setMore(left)
    const seen = new Set(placed.map((p) => p.id))
    for (const l of chips) if (!seen.has(l.id)) move(nodes.current.get(l.id), null)
    for (const p of placed) {
      const el = nodes.current.get(p.id)
      if (!el) continue
      move(el, { x: 6, y: p.y })
      el.dataset.off = p.off ?? ''
    }
    const y = at == null ? null : view.y(at)
    const line = y == null ? null : Math.min(Math.max(y, 0), height)
    move(nodes.current.get('handle'), line == null ? null : { x: view.width() - HANDLE - 4, y: line })
    // Past the line in the direction of the drag, so it never covers the label at the old price.
    const old = level && Number.isFinite(level.price) ? view.y(level.price * priceScale) : null
    const past = line == null ? 0 : line + (old != null && line > old ? 26 : -26)
    move(nodes.current.get('bubble'), line == null ? null : { x: view.width() - 6, y: past < 14 ? past + 52 : past > height - 14 ? past - 52 : past })
    const sheet = nodes.current.get('menu')
    if (menu && sheet)
      move(sheet, { x: Math.max(4, Math.min(menu.x + 10, view.width() - sheet.offsetWidth - 4)), y: Math.max(4, Math.min(menu.y + 8, host.clientHeight - sheet.offsetHeight - 4)) })
    active?.points.forEach((q, i) => {
      const p = view.px(q)
      if (active.kind === 'hline') p.x = view.width() / 2
      const inside = p.x > -10 && p.x < view.width() + 10 && p.y > -10 && p.y < height + 10
      move(nodes.current.get(`anchor${i}`), inside ? p : null)
    })
  })
  useLayoutEffect(() => view.onDraw(() => position()), [view])
  useLayoutEffect(() => {
    const legend = host.parentElement?.querySelector<HTMLElement>('[data-legend]')
    top.current = Math.min(Math.max(CHIPS_TOP, legend ? legend.offsetTop + legend.offsetHeight + CHIP_GAP / 2 : 0), view.height() / 3)
    position()
  })

  // ---- What it says
  const listed = levels.filter((l) => l.kind || Number.isFinite(l.price))
  const count = levels.filter((l) => Number.isFinite(l.price) && !isHidden(l)).length
  const hiddenCount = levels.filter((l) => Number.isFinite(l.price) && isHidden(l)).length
  const m = measured?.length === 2 ? measured : null

  const overlay = (
    <div className="isolate absolute inset-0 overflow-hidden">
      {tool && <div className="pointer-events-auto absolute inset-0 z-20 cursor-crosshair touch-none" data-testid="draw-surface" {...place} />}
      {chips.map((l) => {
        const e = effectOf(l, l.price, holdings)
        return (
          <button
            key={l.id}
            ref={node(l.id)}
            type="button"
            aria-label={`${l.title} at ${show(l.price * priceScale)}${e.short ? `, ${e.long}` : ''}. Change it`}
            aria-pressed={pick?.id === l.id}
            onPointerDown={(ev) => {
              swallowClick.current = false
              if (ev.pointerType !== 'touch') grab(ev, l) // a finger here may be scrolling the page: it taps, then uses the handle
            }}
            onPointerMove={pull}
            onPointerUp={release}
            onPointerCancel={(ev) => release(ev, true)}
            onClick={() => {
              if (swallowClick.current) swallowClick.current = false
              else choose(pick?.id === l.id ? null : { id: l.id, price: null })
            }}
            style={{ '--c': `var(${l.color})` } as CSSProperties}
            className={cx(
              // The part before the label stretches its touch area to 44 px, under its neighbours' labels.
              'pointer-events-auto absolute h-5 -translate-y-1/2 cursor-ns-resize rounded border border-(--c) bg-surface px-1.5 font-mono text-[10.5px] leading-none whitespace-nowrap text-text tabular-nums select-none',
              'before:absolute before:-inset-x-1.5 before:-inset-y-3 before:-z-10 focus-visible:ring-2 focus-visible:ring-accent/60 focus-visible:outline-none',
              'data-[off=down]:after:ml-1 data-[off=down]:after:content-["↓"] data-[off=up]:after:ml-1 data-[off=up]:after:content-["↑"]',
              pick?.id === l.id && 'ring-2 ring-(--c)/40',
            )}
          >
            <b className="font-semibold">{l.title}</b> {fmtIn(l.price * priceScale, currency)}
            {e.short && <span className="text-muted"> {e.short}</span>}
          </button>
        )
      })}
      {more > 0 && (
        <button type="button" onClick={() => onPanel('levels')} className="pointer-events-auto absolute bottom-7 left-1.5 rounded bg-surface px-1.5 py-1 text-[11px] text-accent-ink underline">
          +{more} more
        </button>
      )}
      {level && at != null && !pick?.removing && level.drag && (
        <button
          ref={node('handle')}
          type="button"
          role="slider"
          aria-orientation="vertical"
          aria-label={`${level.title} price`}
          aria-valuemin={0}
          aria-valuemax={roundPrice(at * 2)}
          aria-valuenow={at}
          aria-valuetext={`${show(at)}${effect?.pct != null ? `, ${pctText(effect.pct)} from the price` : ''}`}
          onPointerDown={(e) => grab(e, level)}
          onPointerMove={pull}
          onPointerUp={release}
          onPointerCancel={(e) => release(e, true)}
          onKeyDown={(e) => {
            const by = { ArrowUp: NUDGE, ArrowDown: -NUDGE, PageUp: 10 * NUDGE, PageDown: -10 * NUDGE }[e.key]
            if (by == null) return
            e.preventDefault()
            nudge(by)
          }}
          style={{ '--c': `var(${level.color})` } as CSSProperties}
          className="group pointer-events-auto absolute z-10 grid size-11 -translate-y-1/2 cursor-ns-resize touch-none place-items-center select-none focus-visible:outline-none"
        >
          <span aria-hidden="true" className="grid size-7 place-items-center rounded-full border-2 border-(--c) bg-surface text-[13px] leading-none text-text shadow group-focus-visible:ring-2 group-focus-visible:ring-accent">
            ↕
          </span>
        </button>
      )}
      {dragging && at != null && effect && (
        <div ref={node('bubble')} className="absolute z-10 -translate-x-full -translate-y-1/2 rounded-md bg-ink px-2 py-1 font-mono text-[11.5px] whitespace-nowrap text-ink-fg tabular-nums shadow">
          {show(at)} · {pctText(effect.pct)}
          {effect.short && <> · {effect.short}</>}
        </div>
      )}
      {!tool && active && active.points.map((_, i) => (
        <div
          key={i}
          ref={node(`anchor${i}`)}
          aria-hidden="true"
          data-testid="anchor"
          {...anchors(selected ?? active, i)}
          className="pointer-events-auto absolute z-10 grid size-11 -translate-x-1/2 -translate-y-1/2 cursor-move touch-none place-items-center"
        >
          <span className="size-3.5 rounded-full border-2 bg-surface shadow" style={{ borderColor: colors[active.color] }} />
        </div>
      ))}
      {menu && (
        <div
          ref={node('menu')}
          role="group"
          aria-label={`At ${show(menu.price)}`}
          className="card pointer-events-auto absolute z-30 w-56 overflow-hidden py-1 shadow-[0_12px_32px_-12px_rgb(15_27_45/0.45)]"
        >
          <div className="flex items-center justify-between gap-2 pl-3 font-mono text-[12px] text-text tabular-nums">
            <span>
              {show(menu.price)} <span className="text-muted">{base.price ? pctText((usdAt(menu.price) / base.price - 1) * 100) : ''}</span>
            </span>
            <button type="button" aria-label="Close" onClick={() => setMenu(null)} className="grid size-11 place-items-center text-muted hover:text-text sm:size-8">
              <IconX size={14} />
            </button>
          </div>
          {notesAt(menu.index).map((t, i) => <p key={i} className="px-3 pb-1 text-[11.5px] text-muted">{t}</p>)}
          {levelActions(menu.price, 'flex-col items-stretch')}
        </div>
      )}
    </div>
  )

  /** What can be put at a price; the tap menu, and the typed price in the Levels panel. */
  function levelActions(price: number, className: string) {
    const usd = usdAt(price)
    const mark = base.price
    const held = base.position
    const long = held ? held.qty > 0 : base.ticket?.side !== 'sell'
    const from = held ? mark : (base.ticket?.entry ?? mark)
    const isStop = from != null && usd < from === long
    const what = isStop ? 'stop' : 'target'
    const target = levels.find((l) => l.kind === what)
    const items: { label: string; run: () => void }[] = []
    if (mark && usd !== mark) items.push({ label: 'Alert me here', run: () => void alertAt(price) })
    if (held && target) items.push({ label: `${Number.isFinite(target.price) ? 'Move' : 'Set'} ${what} here`, run: () => choose({ id: what, price }) })
    else if (!held && from) items.push({ label: `Set the ticket's ${what} here`, run: () => (onTicket(isStop ? { stop: String(roundPrice(usd)) } : { take: String(roundPrice(usd)) }), drop()) })
    if (mark && usd !== mark) {
      const side: OrderSide = usd < mark ? 'buy' : 'sell'
      items.push({ label: `${side === 'buy' ? 'Buy' : 'Sell'} limit here`, run: () => (onTicket({ side, limit: String(roundPrice(usd)) }, true), drop()) })
    }
    items.push({ label: 'Draw a line here', run: () => (setMenu(null), add(make('hline', [{ t: view.bars().at(-1)?.t ?? 1, price }]))) })
    return (
      <div className={cx('flex', className)}>
        {items.map((i) => (
          <button key={i.label} type="button" disabled={busy} onClick={i.run} className={cx(tap, 'rounded-md px-3 text-left text-[13px] text-text hover:bg-surface-2 focus-visible:bg-surface-2 focus-visible:outline-none disabled:opacity-45')}>
            {i.label}
          </button>
        ))}
      </div>
    )
  }

  return (
    <>
      {createPortal(overlay, host)}
      {error && !(level && at != null) && <p role="alert" className="border-t border-border px-4 py-2 text-[12.5px] text-down">{error}</p>}

      {level && at != null && effect && (
        <LevelBar
          key={level.id}
          level={level}
          price={at}
          text={show(at)}
          moved={pick?.price != null}
          removing={!!pick?.removing}
          effect={effect}
          busy={busy}
          error={error}
          isTicket={isTicket}
          dragging={dragging}
          onPrice={setAt}
          onNudge={nudge}
          onConfirm={confirm}
          onCancel={drop}
          onHide={() => {
            toggleHidden(level)
            drop()
          }}
          onRemove={() => {
            if (isTicket) {
              putTicket(level.kind as TicketLevel, null)
              drop()
            } else if (pick?.removing) void remove()
            else setPick({ id: level.id, price: null, removing: true })
          }}
        />
      )}

      {tool && (
        <Bar label="Drawing">
          <p role="status" className="min-w-0 flex-1 text-[13px] text-text">{first ? 'Now the second point.' : KINDS.find((k) => k.kind === tool)!.how}</p>
          <Button variant="secondary" size="sm" className={tap} onClick={() => start(null)}>Cancel</Button>
        </Bar>
      )}
      {m && !tool && <MeasureBar key={`${m[0].t}${m[0].price}${m[1].t}${m[1].price}`} points={m} bars={indexOfTime(view.bars(), m[1].t, view.step()) - indexOfTime(view.bars(), m[0].t, view.step())} show={show} holdings={holdings} onClose={() => setMeasured(null)} />}
      {note && (
        <form
          aria-label="New note"
          className="flex items-center gap-2 border-t border-border px-3 py-2 sm:px-4"
          onSubmit={(e) => {
            e.preventDefault()
            const text = note.text.trim()
            if (text) add(make('text', [note.point], text))
            setNote(null)
          }}
        >
          <Input autoFocus aria-label="Note" maxLength={MAX_NOTE} value={note.text} placeholder="What to remember here" onChange={(e) => setNote({ ...note, text: e.target.value })} className="h-11 min-w-0 flex-1 text-[16px] sm:h-8 sm:text-sm" />
          <Button type="submit" size="sm" className={tap} disabled={!note.text.trim()}>Save</Button>
          <Button variant="ghost" size="sm" className={tap} onClick={() => setNote(null)}>Cancel</Button>
        </form>
      )}
      {selected && !tool && (
        <DrawingBar
          key={selected.id}
          drawing={draft ?? selected}
          onChange={(d) => change(selected, d)}
          onColor={(c) => {
            setColor(c)
            change(selected, { ...selected, color: c })
          }}
          onDelete={() => deleteDrawing(selected)}
          onClose={() => select(null)}
        />
      )}

      {panel === 'levels' && (
        <Panel label="Levels">
          <SetLevel currency={currency}>{(price) => levelActions(price, 'flex-wrap')}</SetLevel>
          {hiddenCount > 0 && <p className="py-1 text-[12px] text-muted">{count} on the chart, {hiddenCount} hidden. A hidden stop or alert still works.</p>}
          <ul>
            {listed.map((l) => {
              const set = Number.isFinite(l.price)
              const e = set ? effectOf(l, l.price, holdings) : null
              return (
                <li key={l.id} className="flex items-center gap-2 border-b border-border/60 last:border-0">
                  <Swatch color={l.color} dotted={l.dotted} />
                  <span className={cx('min-w-0 flex-1 truncate text-[13px] text-text', isHidden(l) && 'opacity-60')}>
                    {l.title} <span className="font-mono text-[12.5px] tabular-nums">{set ? show(l.price * priceScale) : 'not set'}</span>
                    {e && <span className="text-[12px] text-muted"> {pctText(e.pct)}{l.drag && e.short ? ` · ${e.long}` : ''}</span>}
                  </span>
                  {l.drag && (
                    <ToolButton
                      disabled={!set && !base.price}
                      aria-label={`${set ? 'Move' : 'Set'} ${l.title.toLowerCase()}${set ? ` at ${show(l.price * priceScale)}` : ''}`}
                      onClick={() => {
                        const long = (base.position?.qty ?? 1) > 0
                        choose({ id: l.id, price: set || !base.price ? null : roundPrice(base.price * priceScale * ((l.kind === 'stop') === long ? 0.98 : 1.02)) })
                      }}
                    >
                      {set ? 'Move' : 'Set'}
                    </ToolButton>
                  )}
                  {set && (
                    <button type="button" aria-label={`${isHidden(l) ? 'Show' : 'Hide'} ${l.title.toLowerCase()} at ${show(l.price * priceScale)}`} aria-pressed={isHidden(l)} onClick={() => toggleHidden(l)} className="grid size-11 place-items-center rounded-md text-muted hover:text-text sm:size-8">
                      {isHidden(l) ? <IconEyeOff size={16} /> : <IconEye size={16} />}
                    </button>
                  )}
                </li>
              )
            })}
          </ul>
          <label className={cx(tap, 'inline-flex cursor-pointer items-center gap-2 text-[13px] text-text')}>
            <input type="checkbox" checked={prefs.fills} onChange={(e) => onPrefs({ fills: e.target.checked })} className="size-4 accent-[var(--accent)]" />
            Mark my entries and exits on the bars
          </label>
        </Panel>
      )}

      {panel === 'draw' && (
        <Panel label="Draw">
          <div className="flex flex-wrap items-center gap-1">
            {KINDS.map(({ kind, label, icon }) => (
              <ToolButton key={kind} on={tool === kind} onClick={() => start(tool === kind ? null : kind)}>
                <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round"><path d={icon} /></svg>
                {label}
              </ToolButton>
            ))}
            <ToolButton disabled={!canUndo} onClick={undo}>Undo</ToolButton>
          </div>
          {drawingsError && (
            <p role="alert" className="py-1 text-[12.5px] text-down">
              {drawingsError} <button type="button" onClick={retry} className={cx(tap, 'px-1 underline')}>Try again</button>
            </p>
          )}
          {list.length > shown.length && <p className="py-1 text-[12px] text-muted">{list.length - shown.length} more drawn in {[...new Set(list.filter((d) => d.currency !== currency).map((d) => d.currency))].join(', ')}: switch the display currency to see them.</p>}
          {shown.length > 0 ? (
            <ul aria-label="Drawings">
              {shown.map((d) => (
                <li key={d.id} className="flex items-center gap-2 border-b border-border/60 last:border-0">
                  <Swatch color={DRAWING_COLORS[d.color]} />
                  <button type="button" aria-pressed={d.id === selectedId} onClick={() => select(d.id === selectedId ? null : d.id)} className={cx(tap, 'min-w-0 flex-1 truncate text-left text-[13px] text-text')}>
                    {nameOf(d.kind)} <span className="font-mono text-[12.5px] text-muted tabular-nums">{d.kind === 'text' ? d.text : d.points.map((p) => show(p.price)).join(' → ')}</span>
                  </button>
                  <button type="button" aria-label={`Delete ${nameOf(d.kind).toLowerCase()} at ${show(d.points[0].price)}`} onClick={() => deleteDrawing(d)} className="grid size-11 place-items-center rounded-md text-muted hover:text-down sm:size-8">
                    <IconTrash size={15} />
                  </button>
                </li>
              ))}
            </ul>
          ) : (
            !drawingsError && <p className="py-1 text-[12px] text-muted">Drawings are saved to your account and show on every interval.</p>
          )}
        </Panel>
      )}
    </>
  )
}

const move = (el: HTMLElement | undefined, p: Px | null) => {
  if (!el) return
  el.style.visibility = p && Number.isFinite(p.x + p.y) ? '' : 'hidden'
  if (p) [el.style.left, el.style.top] = [`${p.x}px`, `${p.y}px`]
}

/** What the selected thing is and what to do with it, under the chart. It scrolls into view, but never during a drag (`hold`). */
function Bar({ label, hold, children }: { label: string; hold?: boolean; children: ReactNode }) {
  const el = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!hold) el.current?.scrollIntoView?.({ block: 'nearest' })
  }, [hold])
  return (
    // The margin clears a phone's fixed Copilot / Trade bar and tab bar.
    <div ref={el} role="group" aria-label={label} className="flex scroll-mb-32 flex-wrap items-center gap-2 border-t border-border bg-surface px-3 py-2 sm:px-4 md:scroll-mb-4">
      {children}
    </div>
  )
}

/** A price field that keeps half-typed text to itself. */
function PriceInput({ label, value, onChange, invalid }: { label: string; value: number; onChange: (n: number) => void; invalid?: boolean }) {
  const [text, setText] = useState<string | null>(null)
  return (
    <Input
      type="number"
      inputMode="decimal"
      min={0}
      step="any"
      aria-label={label}
      aria-invalid={invalid || undefined}
      value={text ?? String(value)}
      onChange={(e) => {
        setText(e.target.value)
        if (Number(e.target.value) > 0) onChange(Number(e.target.value))
      }}
      onBlur={() => setText(null)}
      className="h-11 w-28! px-2 font-mono text-[16px] tabular-nums sm:h-8 sm:text-[13px]"
    />
  )
}

function LevelBar({
  level, price, text, moved, removing, effect, busy, error, isTicket, dragging, onPrice, onNudge, onConfirm, onCancel, onHide, onRemove,
}: {
  level: Level
  price: number
  text: string
  moved: boolean
  removing: boolean
  effect: Effect
  busy: boolean
  error: string
  isTicket: boolean
  dragging: boolean
  onPrice: (p: number) => void
  onNudge: (by: number) => void
  onConfirm: () => void
  onCancel: () => void
  onHide: () => void
  onRemove: () => void
}) {
  const noun = level.kind === 'order' ? 'order' : level.title.toLowerCase()
  const asks = moved && !isTicket
  const heading = removing
    ? level.kind === 'stop' ? `Remove the stop at ${text}? Nothing then closes this position if the price goes against it.`
    : level.kind === 'target' ? `Remove the target at ${text}?` : `Cancel ${level.kind === 'order' ? `the limit ${level.alert?.action}` : 'the alert'} at ${text}?`
    : asks ? question(level, text, effect) : `${level.title} ${text}`
  return (
    <Bar label={`${level.title} level`} hold={dragging}>
      <div className="min-w-0 basis-full" aria-live="polite">
        <p className="text-[14px] font-medium text-text">{heading}</p>
        {!removing && (
          <p className="text-[12.5px] text-muted">
            {[effect.pct != null && `${pctText(effect.pct)} from the price`, effect.long, isTicket ? 'on the ticket, nothing placed yet' : (level.kind === 'stop' || level.kind === 'target') && 'paper position'].filter(Boolean).join(' · ')}
          </p>
        )}
        {!removing && effect.problem && <p className="text-[12.5px] text-down">{effect.problem}</p>}
        {!removing && effect.warning && <p className="text-[12.5px] text-down">{effect.warning}</p>}
        {error && <p role="alert" className="text-[12.5px] text-down">{error}</p>}
      </div>
      {removing ? (
        <>
          <Button variant="danger" size="sm" className={tap} loading={busy} onClick={onRemove}>{level.alert ? 'Yes, cancel it' : `Remove ${noun}`}</Button>
          <Button variant="secondary" size="sm" className={tap} disabled={busy} onClick={onCancel}>Keep it</Button>
        </>
      ) : (
        <>
          <div className="flex items-center gap-1">
            <Button variant="secondary" size="sm" className={cx(tap, 'min-w-11 px-2')} aria-label="Down 0.1%" onClick={() => onNudge(-NUDGE)}>−</Button>
            <PriceInput label={`${level.title} price`} value={price} invalid={!!effect.problem} onChange={onPrice} />
            <Button variant="secondary" size="sm" className={cx(tap, 'min-w-11 px-2')} aria-label="Up 0.1%" onClick={() => onNudge(NUDGE)}>+</Button>
          </div>
          <div className="ml-auto flex items-center gap-1">
            {asks ? (
              <>
                <Button variant="secondary" size="sm" className={tap} disabled={busy} onClick={onCancel}>Cancel</Button>
                <Button size="sm" className={tap} loading={busy} disabled={!!effect.problem} onClick={onConfirm}>{Number.isFinite(level.price) ? 'Move' : 'Set'} {noun}</Button>
              </>
            ) : (
              <>
                {level.removable && <Button variant="ghost" size="sm" className={tap} onClick={onRemove}>{level.alert ? `Cancel ${noun}` : 'Remove'}</Button>}
                <Button variant="ghost" size="sm" className={tap} onClick={onHide}>Hide</Button>
                <Button variant="secondary" size="sm" className={tap} onClick={onCancel}>Done</Button>
              </>
            )}
          </div>
        </>
      )}
    </Bar>
  )
}

const LEVERAGES = [1, 2, 3, 5, 10, 20, 50]
/** "−4.2% · 12 bars, 12 h · −84% of margin at 20×". */
function MeasureBar({ points: [a, b], bars, show, holdings: h, onClose }: { points: DrawingPoint[]; bars: number; show: (p: number) => string; holdings: Holdings; onClose: () => void }) {
  const [leverage, setLeverage] = useState(h.leverage)
  const [side, setSide] = useState<'long' | 'short'>((h.position ? h.position.qty > 0 : h.ticket?.side !== 'sell') ? 'long' : 'short')
  const r = measure(a.price, b.price, bars, leverage, side)
  return (
    <Bar label="Measured move">
      <div className="min-w-0 basis-full" aria-live="polite">
        <p className="font-mono text-[14px] font-medium text-text tabular-nums">
          {pctText(r.pct)} = {r.marginPct >= 0 ? '+' : '−'}{Math.abs(r.marginPct).toFixed(0)}% of margin at {leverage}×
        </p>
        <p className="text-[12.5px] text-muted">
          {show(a.price)} → {show(b.price)} · {Math.abs(bars)} {Math.abs(bars) === 1 ? 'bar' : 'bars'}, {spanText(b.t - a.t)} · before fees and funding
        </p>
        {r.marginPct <= -100 && <p className="text-[12.5px] text-down">More than the margin: a {side} at {leverage}× is liquidated before this.</p>}
      </div>
      <div role="group" aria-label="Side" className="flex">
        {(['long', 'short'] as const).map((s) => <ToolButton key={s} on={side === s} onClick={() => setSide(s)}>{s === 'long' ? 'Long' : 'Short'}</ToolButton>)}
      </div>
      <label className="inline-flex items-center gap-1.5 text-[12.5px] text-muted">
        Leverage
        <select value={leverage} onChange={(e) => setLeverage(Number(e.target.value))} className={cx(tap, 'rounded-lg border border-border bg-surface px-2 font-mono text-[13px] text-text')}>
          {[...new Set([...LEVERAGES, h.leverage])].sort((x, y) => x - y).map((l) => <option key={l} value={l}>{l}×</option>)}
        </select>
      </label>
      <Button variant="secondary" size="sm" className={cx(tap, 'ml-auto')} onClick={onClose}>Done</Button>
    </Bar>
  )
}

function DrawingBar({ drawing: d, onChange, onColor, onDelete, onClose }: { drawing: Drawing; onChange: (d: Drawing) => void; onColor: (c: DrawingColor) => void; onDelete: () => void; onClose: () => void }) {
  const [text, setText] = useState(d.text)
  return (
    <Bar label="Selected drawing">
      <span className="text-[13px] font-medium text-text">{nameOf(d.kind)}</span>
      {d.kind === 'text' ? (
        <Input aria-label="Note" maxLength={MAX_NOTE} value={text} onChange={(e) => setText(e.target.value)} onBlur={() => text.trim() && text.trim() !== d.text && onChange({ ...d, text: text.trim() })} onKeyDown={(e) => e.key === 'Enter' && e.currentTarget.blur()} className="h-11 min-w-0 basis-full text-[16px] sm:h-8 sm:flex-1 sm:basis-0 sm:text-sm" />
      ) : (
        d.points.map((p, i) => <PriceField key={i} label={d.points.length > 1 ? `Price ${i + 1}` : 'Price'} value={p.price} onChange={(price) => onChange({ ...d, points: d.points.map((q, j) => (j === i ? { ...q, price } : q)) })} />)
      )}
      <div role="group" aria-label="Colour" className="flex">
        {(Object.keys(DRAWING_COLORS) as DrawingColor[]).map((c) => (
          <button key={c} type="button" aria-label={c} aria-pressed={d.color === c} onClick={() => onColor(c)} className="grid size-11 place-items-center rounded-md sm:size-8">
            <span className={cx('size-4 rounded-full', d.color === c && 'ring-2 ring-text ring-offset-2 ring-offset-surface')} style={{ background: DRAWING_COLORS[c].startsWith('--') ? `var(${DRAWING_COLORS[c]})` : DRAWING_COLORS[c] }} />
          </button>
        ))}
      </div>
      <div className="ml-auto flex items-center gap-1">
        <Button variant="ghost" size="sm" className={tap} onClick={onDelete}><IconTrash size={14} /> Delete</Button>
        <Button variant="secondary" size="sm" className={tap} onClick={onClose}>Done</Button>
      </div>
    </Bar>
  )
}

/** A drawing's price: saved when the field is left, so typing "1712" is one change to undo, not four. */
function PriceField({ label, value, onChange }: { label: string; value: number; onChange: (n: number) => void }) {
  const [text, setText] = useState<string | null>(null)
  return (
    <Input
      type="number"
      inputMode="decimal"
      min={0}
      step="any"
      aria-label={label}
      value={text ?? String(value)}
      onChange={(e) => setText(e.target.value)}
      onKeyDown={(e) => e.key === 'Enter' && e.currentTarget.blur()}
      onBlur={() => {
        if (text != null && Number(text) > 0 && Number(text) !== value) onChange(Number(text))
        setText(null)
      }}
      className="h-11 w-28! px-2 font-mono text-[16px] tabular-nums sm:h-8 sm:text-[13px]"
    />
  )
}

/** The way to the tap menu without a pointer: type a price, then choose what goes there. */
function SetLevel({ currency, children }: { currency: string; children: (price: number) => ReactNode }) {
  const [text, setText] = useState('')
  const price = Number(text)
  return (
    <div className="flex flex-wrap items-center gap-2 pb-1">
      <label className="inline-flex items-center gap-2 text-[13px] text-text">
        <IconBell size={15} className="text-muted" />
        <span className="whitespace-nowrap">At ({currency})</span>
        <Input type="number" inputMode="decimal" min={0} step="any" value={text} onChange={(e) => setText(e.target.value)} className="h-11 w-28! px-2 font-mono text-[16px] tabular-nums sm:h-8 sm:text-[13px]" />
      </label>
      {price > 0 ? children(price) : <span className="text-[12px] text-muted">or tap the chart there</span>}
    </div>
  )
}
