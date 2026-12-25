import { useLayoutEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react'
import { fmtShare, fmtTimes, type HoldGroup, type HoldRung } from '../../lib/hold'

const H = 208
const PAD = { top: 14, right: 14, bottom: 30, left: 38 }
const TICKS = [1, 2, 3, 5, 10, 20, 50, 100]

/** A point worth a name on the curve: the user's own leverage, or the one with more money behind it. */
export type ChartPoint = { leverage: number; pct: number }

/** Share of past holds liquidated against effective leverage (log scale), with its 95% range and up to two named points. */
export function SurvivalChart({ group, points, title }: { group: HoldGroup; points: ChartPoint[]; title: string }) {
  const box = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(340)
  const [at, setAt] = useState<number | null>(null)
  useLayoutEffect(() => {
    const el = box.current!
    const measure = () => el.clientWidth && setWidth(el.clientWidth)
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const seen = new ResizeObserver(measure)
    seen.observe(el)
    return () => seen.disconnect()
  }, [])

  const rungs = group.rungs
  const top = rungs.at(-1)?.leverage ?? 1
  const x = (l: number) => PAD.left + ((width - PAD.left - PAD.right) * Math.log(Math.max(l, 1))) / Math.log(Math.max(top, 1.01))
  const y = (pct: number) => PAD.top + (H - PAD.top - PAD.bottom) * (1 - pct / 100)
  const line = (v: (r: HoldRung) => number, rows = rungs) => rows.map((r) => `${x(r.leverage).toFixed(1)},${y(v(r)).toFixed(1)}`).join(' ')
  const picked = at == null ? undefined : rungs[at]

  const move = (e: PointerEvent<SVGSVGElement>) => {
    const px = e.clientX - e.currentTarget.getBoundingClientRect().left
    let best = 0
    rungs.forEach((r, i) => Math.abs(x(r.leverage) - px) < Math.abs(x(rungs[best].leverage) - px) && (best = i))
    setAt(best)
  }
  const key = (e: KeyboardEvent) => {
    const step = { ArrowLeft: -1, ArrowRight: 1 }[e.key]
    if (e.key === 'Escape') setAt(null)
    if (!step) return
    e.preventDefault()
    setAt((i) => Math.min(Math.max((i ?? (step > 0 ? -1 : rungs.length)) + step, 0), rungs.length - 1))
  }

  return (
    <figure>
      <figcaption className="text-[13px] font-medium text-text">{title}</figcaption>
      <div ref={box} className="relative mt-2">
        <svg
          width={width}
          height={H}
          role="img"
          tabIndex={0}
          aria-label={`${title}. ${rungs.filter((r) => TICKS.includes(r.leverage)).map((r) => `${r.leverage}×: ${fmtShare(r.liquidatedPct)}`).join(', ')}.`}
          className="block max-w-full touch-pan-y rounded-md"
          onPointerMove={move}
          onPointerDown={move}
          onPointerLeave={() => setAt(null)}
          onKeyDown={key}
          onBlur={() => setAt(null)}
        >
          {[0, 25, 50, 75, 100].map((v) => (
            <g key={v}>
              <line x1={PAD.left} x2={width - PAD.right} y1={y(v)} y2={y(v)} stroke="var(--border)" />
              <text x={PAD.left - 7} y={y(v) + 3.5} textAnchor="end" className="fill-muted font-mono text-[10.5px]">
                {v}%
              </text>
            </g>
          ))}
          {TICKS.filter((t) => t <= top).map((t) => (
            <text key={t} x={x(t)} y={H - 10} textAnchor="middle" className="fill-muted font-mono text-[10.5px]">
              {t}×
            </text>
          ))}
          <polygon points={`${line((r) => r.highPct)} ${line((r) => r.lowPct, rungs.toReversed())}`} fill="var(--accent-ink)" opacity={0.14} />
          <polyline points={line((r) => r.liquidatedPct)} fill="none" stroke="var(--accent-ink)" strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
          {picked && <line x1={x(picked.leverage)} x2={x(picked.leverage)} y1={PAD.top} y2={H - PAD.bottom} stroke="var(--muted)" />}
          {points.map((p, i) => {
            const px = x(Math.min(p.leverage, top))
            // The curve climbs to the right, so there is room above it on the left and below it on the right.
            const low = p.pct < 50
            const near = low ? px < PAD.left + 84 : px < width / 2
            return (
              <g key={i}>
                <circle cx={px} cy={y(p.pct)} r={5} fill="var(--accent-ink)" stroke="var(--surface)" strokeWidth={2} />
                {!picked && (
                  <text
                    x={px + (near ? (low ? -4 : 8) : low ? -6 : 4)}
                    y={y(p.pct) + (low ? -14 : 22)}
                    textAnchor={near ? 'start' : 'end'}
                    className="fill-text text-[12px] font-semibold"
                    stroke="var(--surface)"
                    strokeWidth={4}
                    paintOrder="stroke"
                  >
                    {fmtTimes(p.leverage)}: {fmtShare(p.pct)}
                  </text>
                )}
              </g>
            )
          })}
          {picked && <circle cx={x(picked.leverage)} cy={y(picked.liquidatedPct)} r={5} fill="var(--accent-ink)" stroke="var(--surface)" strokeWidth={2} />}
        </svg>
        {picked && (
          <div
            role="status"
            className="pointer-events-none absolute top-1 z-10 w-44 rounded-lg border border-border bg-surface px-3 py-2 text-[12px] leading-snug text-muted shadow-md"
            style={x(picked.leverage) > width / 2 ? { left: PAD.left } : { right: PAD.right }}
          >
            <strong className="block text-[13px] font-semibold text-text">
              {fmtTimes(picked.leverage)}: {fmtShare(picked.liquidatedPct)} liquidated
            </strong>
            95% range {Math.round(picked.lowPct)}–{Math.round(picked.highPct)}%
            {picked.wonLaterPct != null && <span className="block">{fmtShare(picked.wonLaterPct)} of those would have won</span>}
          </div>
        )}
      </div>
      <p className="mt-1 text-center text-[12px] text-muted">Effective leverage: position ÷ money behind it</p>
    </figure>
  )
}
