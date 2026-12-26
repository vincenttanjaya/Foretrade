// Form controls at a thumb's size (44 px), shared by the pages that answer while you type.
import { useId, useState, type FormEvent, type ReactNode } from 'react'
import { cx } from '../../lib/cx'
import { fmtUsd } from '../../lib/format'
import { useInstruments } from '../../lib/instruments'
import { Button } from './Button'
import { Input } from './Input'

const usd = (x: number) => fmtUsd(x, { decimals: Math.abs(x) >= 100 || Number.isInteger(x) ? 0 : 2 })

export function Slider({ label, value, min, max, step = 1, text, hint, onChange }: { label: string; value: number; min: number; max: number; step?: number; text: string; hint?: string; onChange: (v: number) => void }) {
  const id = useId()
  return (
    <div>
      <div className="flex items-baseline justify-between gap-3">
        <label htmlFor={id} className="label">
          {label}
        </label>
        <output htmlFor={id} className="text-right font-mono text-[13.5px] font-medium tabular-nums">
          {text}
        </output>
      </div>
      <input
        id={id}
        type="range"
        min={min}
        max={max}
        step={step}
        value={value}
        aria-valuetext={text}
        aria-describedby={hint ? `${id}-hint` : undefined}
        onChange={(e) => onChange(Number(e.target.value))}
        className="block h-11 w-full cursor-pointer accent-accent"
      />
      {hint && (
        <p id={`${id}-hint`} className="-mt-1 text-[12px] leading-snug text-muted">
          {hint}
        </p>
      )}
    </div>
  )
}

export function NumberField({ label, value, onChange, prefix, hint, placeholder, optional, min = 1e-9, max = 1e9 }: {
  label: string
  value: number | null
  onChange: (v: number | null) => void
  prefix?: string
  hint?: string
  placeholder?: string
  optional?: boolean
  min?: number
  max?: number
}) {
  const id = useId()
  const [text, setText] = useState(value == null ? '' : String(value))
  const read = (t: string) => (t.trim() === '' ? null : Number(t))
  // A value set elsewhere (a chip, a link) replaces what was typed; the field's own edits already match.
  const [last, setLast] = useState(value)
  if (value !== last) {
    setLast(value)
    if (read(text) !== value) setText(value == null ? '' : String(value))
  }
  const n = read(text)
  const wrong = n == null ? !optional : !(n >= min && n <= max)
  return (
    <div>
      <label htmlFor={id} className="label mb-1.5 block">
        {label}
      </label>
      <div className="relative">
        {prefix && (
          <span aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 font-mono text-sm text-muted">
            {prefix}
          </span>
        )}
        <Input
          id={id}
          type="number"
          inputMode="decimal"
          step="any"
          min={min}
          placeholder={placeholder}
          value={text}
          onChange={(e) => {
            setText(e.target.value)
            const v = read(e.target.value)
            if (v == null ? optional : v >= min && v <= max) onChange(v)
          }}
          aria-invalid={wrong || undefined}
          aria-describedby={hint || wrong ? `${id}-hint` : undefined}
          className={cx('h-11 font-mono text-[16px] tabular-nums', prefix && 'pl-7')}
        />
      </div>
      {(hint || wrong) && (
        <p id={`${id}-hint`} className={cx('mt-1.5 text-[12px] leading-snug', wrong ? 'text-down' : 'text-muted')}>
          {wrong ? (max < 1e9 ? `From ${usd(min)} to ${usd(max)}.` : 'Type a price.') : hint}
        </p>
      )}
    </div>
  )
}

/** Tabs at a thumb's size. */
export function Choice<T extends string>({ label, value, items, onChange, className }: { label: string; value: T; items: { value: T; label: string }[]; onChange: (v: T) => void; className?: string }) {
  return (
    <div role="group" aria-label={label} className={cx('inline-flex rounded-lg border border-border bg-surface-2 p-0.5', className)}>
      {items.map((i) => (
        <button
          key={i.value}
          type="button"
          aria-pressed={i.value === value}
          onClick={() => onChange(i.value)}
          className={cx(
            'h-11 flex-1 rounded-md px-4 text-[14px] font-medium transition-colors',
            i.value === value ? 'bg-surface text-text shadow-[0_1px_2px_rgb(0_0_0/0.08)]' : 'text-muted hover:text-text',
          )}
        >
          {i.label}
        </button>
      ))}
    </div>
  )
}

export function Chip({ onClick, children }: { onClick: () => void; children: ReactNode }) {
  return (
    <button type="button" onClick={onClick} className="h-11 rounded-lg border border-border px-3 font-mono text-[12.5px] text-muted transition-colors hover:border-muted/50 hover:bg-surface-2 hover:text-text">
      {children}
    </button>
  )
}

/** A ticker, or the name of a stock the app lists. It is read on Enter, on leaving the field, or with the button. */
export function SymbolField({ value, onChange, label = 'Stock', placeholder = 'Ticker, such as ADBE', action = 'Check', className }: {
  value: string
  onChange: (symbol: string) => void
  label?: string
  placeholder?: string
  action?: string
  className?: string
}) {
  const id = useId()
  const { rows } = useInstruments()
  const [text, setText] = useState(value)
  const [last, setLast] = useState(value)
  if (value !== last) {
    setLast(value)
    setText(value)
  }
  const commit = () => {
    const typed = text.trim().toUpperCase()
    if (!typed) return setText(value)
    const named = rows.some((r) => r.symbol === typed) || typed.length < 3 ? undefined : rows.find((r) => r.name.toUpperCase().startsWith(typed))
    const symbol = named?.symbol ?? typed
    setText(symbol)
    onChange(symbol)
  }
  return (
    <form
      role="search"
      className={cx('flex min-w-0 flex-1 gap-2', className)}
      onSubmit={(e: FormEvent) => {
        e.preventDefault()
        commit()
      }}
    >
      <label htmlFor={id} className="sr-only">
        {label}
      </label>
      <Input
        id={id}
        list={`${id}-list`}
        value={text}
        onChange={(e) => setText(e.target.value)}
        onBlur={commit}
        placeholder={placeholder}
        autoCapitalize="characters"
        autoComplete="off"
        spellCheck={false}
        enterKeyHint="go"
        className="h-12 text-[16px] font-medium"
      />
      <datalist id={`${id}-list`}>
        {rows.map((r) => (
          <option key={r.symbol} value={r.symbol}>
            {r.name}
          </option>
        ))}
      </datalist>
      {text.trim().toUpperCase() !== value && text.trim() !== '' && (
        <Button type="submit" className="h-12">
          {action}
        </Button>
      )}
    </form>
  )
}
