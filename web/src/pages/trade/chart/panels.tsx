// The panels that open under the chart for its indicators and for comparing it, and the small parts all panels share.
import { useId, useMemo, useState, type ComponentProps, type ReactNode } from 'react'
import { Input, Select } from '../../../components/ui/Input'
import { cx } from '../../../lib/cx'
import type { ChartInterval } from '../../../lib/types'
import { instrumentOf } from '../../../lib/binance'
import { SYMBOLS } from '../../strategies/strategy'
import { hasSessions } from './indicators'
import { COLORS } from './overlays'
import { lengthOf, MAX_LENGTH, type Prefs } from './prefs'

/** 44 px on a phone, compact with a mouse. */
export const tap = 'min-h-11 sm:min-h-8'

export function Panel({ label, children }: { label: string; children: ReactNode }) {
  return (
    <section aria-label={label} className="border-t border-border bg-surface-2/40 px-3 py-2 sm:px-4">
      {children}
    </section>
  )
}

/** A quiet button of the chart's tool row and panels; `on` for a toggle. */
export function ToolButton({ on, className, ...rest }: ComponentProps<'button'> & { on?: boolean }) {
  return (
    <button
      type="button"
      aria-pressed={on}
      className={cx(
        tap,
        'inline-flex shrink-0 items-center gap-1.5 rounded-md px-2.5 text-[12.5px] font-medium whitespace-nowrap transition-colors focus-visible:ring-2 focus-visible:ring-accent/40 focus-visible:outline-none disabled:opacity-45',
        on ? 'bg-surface-2 text-text ring-1 ring-border' : 'text-muted hover:bg-surface-2 hover:text-text',
        className,
      )}
      {...rest}
    />
  )
}

export const colorCss = (c: string) => (c.startsWith('--') ? `var(${c})` : c)
export function Swatch({ color, dotted }: { color: string; dotted?: boolean }) {
  return <span aria-hidden="true" className={cx('w-3.5 shrink-0 border-t-2', dotted && 'border-dotted')} style={{ borderColor: colorCss(color) }} />
}

/** A length in bars: applied once it reads as one, and put back to the last good one on leaving the field. */
function Length({ label, value, onChange }: { label: string; value: number; onChange: (n: number) => void }) {
  const [text, setText] = useState<string | null>(null)
  const bad = text != null && lengthOf(text) == null
  return (
    <label className="inline-flex items-center gap-1.5 text-[12px] text-muted">
      <span>{label}</span>
      <Input
        type="number"
        inputMode="numeric"
        min={1}
        max={MAX_LENGTH}
        value={text ?? String(value)}
        aria-invalid={bad || undefined}
        title={bad ? `A whole number of bars, 1 to ${MAX_LENGTH}` : undefined}
        onChange={(e) => {
          setText(e.target.value)
          const n = lengthOf(e.target.value)
          if (n != null) onChange(n)
        }}
        onBlur={() => setText(null)}
        className="h-11 w-[4.5rem]! px-2 font-mono text-[13px] tabular-nums sm:h-8"
      />
    </label>
  )
}

function Row({ name, color, hint, on, onToggle, children }: { name: string; color?: string; hint?: string; on: boolean; onToggle: (on: boolean) => void; children?: ReactNode }) {
  const id = useId()
  return (
    <li className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-border/60 py-1 last:border-0">
      <label className={cx(tap, 'inline-flex min-w-[9.5rem] cursor-pointer items-center gap-2 text-[13px] text-text')}>
        <input type="checkbox" checked={on} onChange={(e) => onToggle(e.target.checked)} aria-describedby={hint ? id : undefined} className="size-4 accent-[var(--accent)]" />
        {name}
        {color && <Swatch color={color} />}
      </label>
      {children}
      {hint && <span id={id} className="text-[11.5px] text-muted">{hint}</span>}
    </li>
  )
}

/** Which indicators the chart draws, and over how many bars. */
export function IndicatorPanel({ prefs, onChange, interval, vwap = true }: { prefs: Prefs; onChange: (p: Partial<Prefs>) => void; interval: ChartInterval; vwap?: boolean /* false: the bars have no volume */ }) {
  const average = (i: 0 | 1, patch: Partial<Prefs['averages'][0]>) =>
    onChange({ averages: prefs.averages.map((a, j) => (i === j ? { ...a, ...patch } : a)) as Prefs['averages'] })
  const { bollinger, rsi, macd, atr } = prefs
  return (
    <Panel label="Indicators">
      <ul>
        {([0, 1] as const).map((i) => {
          const a = prefs.averages[i]
          return (
            <Row key={i} name={`Moving average ${i + 1}`} color={i ? COLORS.avg1 : COLORS.avg0} on={a.on} onToggle={(on) => average(i, { on })}>
              <Select aria-label={`Moving average ${i + 1} type`} value={a.type} onChange={(e) => average(i, { type: e.target.value as 'SMA' | 'EMA' })} className="h-11 w-[5.5rem]! text-[13px] sm:h-8">
                <option value="SMA">SMA</option>
                <option value="EMA">EMA</option>
              </Select>
              <Length label="Bars" value={a.length} onChange={(length) => average(i, { length })} />
            </Row>
          )
        })}
        {vwap && <Row name="VWAP" color={COLORS.vwap} on={prefs.vwap} onToggle={(vwap) => onChange({ vwap })} hint={hasSessions(interval) ? "The day's average traded price, from 00:00 UTC" : 'On the 15m, 1h and 4h charts only'} />}
        <Row name="Bollinger bands" color={COLORS.boll} on={bollinger.on} onToggle={(on) => onChange({ bollinger: { ...bollinger, on } })}>
          <Length label="Bars" value={bollinger.length} onChange={(length) => onChange({ bollinger: { ...bollinger, length } })} />
          <label className="inline-flex items-center gap-1.5 text-[12px] text-muted">
            Width
            <Select value={String(bollinger.width)} onChange={(e) => onChange({ bollinger: { ...bollinger, width: Number(e.target.value) } })} className="h-11 w-[5rem]! text-[13px] sm:h-8">
              {[...new Set([1, 1.5, 2, 2.5, 3, bollinger.width])].sort().map((w) => <option key={w} value={w}>{w}σ</option>)}
            </Select>
          </label>
        </Row>
        <Row name="RSI" on={rsi.on} onToggle={(on) => onChange({ rsi: { ...rsi, on } })} hint="Lines at 30 and 70">
          <Length label="Bars" value={rsi.length} onChange={(length) => onChange({ rsi: { ...rsi, length } })} />
        </Row>
        <Row name="MACD" on={macd.on} onToggle={(on) => onChange({ macd: { ...macd, on } })}>
          <Length label="Fast" value={macd.fast} onChange={(fast) => onChange({ macd: { ...macd, fast } })} />
          <Length label="Slow" value={macd.slow} onChange={(slow) => onChange({ macd: { ...macd, slow } })} />
          <Length label="Signal" value={macd.signal} onChange={(signal) => onChange({ macd: { ...macd, signal } })} />
        </Row>
        <Row name="ATR" on={atr.on} onToggle={(on) => onChange({ atr: { ...atr, on } })} hint="How far a bar usually moves">
          <Length label="Bars" value={atr.length} onChange={(length) => onChange({ atr: { ...atr, length } })} />
        </Row>
      </ul>
    </Panel>
  )
}

const INDICES = ['SP500', 'XYZ100']
/** Lays another symbol over the bars, both as % change. */
export function ComparePanel({ symbol, value, onChange, error }: { symbol: string; value: string; onChange: (s: string) => void; error: string }) {
  const id = useId()
  const others = useMemo(() => SYMBOLS.filter(([s]) => s !== symbol && !INDICES.includes(s)).map(([s, name]) => ({ s, name })).sort((a, b) => a.s.localeCompare(b.s)), [symbol])
  const indices = SYMBOLS.filter(([s]) => INDICES.includes(s) && s !== symbol)
  return (
    <Panel label="Compare">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 py-1">
        <label htmlFor={id} className="text-[13px] text-text">Compare {instrumentOf(symbol)} with</label>
        <Select id={id} value={value} onChange={(e) => onChange(e.target.value)} className="h-11 w-full text-[13px] sm:h-8 sm:w-64">
          <option value="">Nothing</option>
          {indices.length > 0 && <optgroup label="Indices">{indices.map(([s, name]) => <option key={s} value={s}>{name}</option>)}</optgroup>}
          <optgroup label="Markets">{others.map(({ s, name }) => <option key={s} value={s}>{s === name ? s : `${s} · ${name}`}</option>)}</optgroup>
        </Select>
        <p className={cx('text-[11.5px]', error ? 'text-down' : 'text-muted')} role={error ? 'alert' : undefined}>
          {error || 'Both lines then show % change since the left edge of the chart, each in its own currency.'}
        </p>
      </div>
    </Panel>
  )
}
