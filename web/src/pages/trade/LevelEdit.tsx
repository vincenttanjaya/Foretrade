// A position's stop or target, edited in place: in the positions table and, as a tile, on its phone card.
import { useLayoutEffect, useRef, useState, type FormEvent } from 'react'
import { IconCheck, IconX } from '../../components/ui/icons'
import { api } from '../../lib/api'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { away } from '../../lib/exits'
import { fmtPrice } from '../../lib/format'
import { usePortfolio } from '../../lib/portfolio'
import type { Position } from '../../lib/types'

type Level = 'stopLoss' | 'takeProfit'
const LEVEL_NAME: Record<Level, string> = { stopLoss: 'stop', takeProfit: 'target' }

/**
 * One protective level of a position: a button ("Add" when unset) that opens an inline price editor. Enter or ✓ saves
 * through PATCH /api/portfolio/positions/:symbol, Esc cancels, × clears; the API's 400 shows under the cell. `tile`: a
 * labelled button as wide as its place, for a thumb.
 */
export function LevelEdit({ position: p, level, className, tile }: { position: Position; level: Level; className?: string; tile?: boolean }) {
  const { setPortfolio } = usePortfolio()
  const value = p[level]
  const name = LEVEL_NAME[level]
  const [text, setText] = useState<string | null>(null) // null = not editing
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const input = useRef<HTMLInputElement>(null)
  // A refused save hands focus back to the field (the disabled ✓ dropped it), so the user can fix it or press Esc:
  // before the message paints, or an Esc right after it would go nowhere.
  useLayoutEffect(() => {
    if (error && !busy) input.current?.focus()
  }, [error, busy])

  async function save(next: number | null) {
    if (next !== null && !(next > 0)) return setError('Enter a price above $0.')
    setBusy(true)
    setError('')
    try {
      const { portfolio } = await api.setProtection(p.symbol, { [level]: next })
      setPortfolio(portfolio)
      setText(null)
    } catch (err) {
      setError(errorMessage(err, `Could not update the ${name}.`))
    } finally {
      setBusy(false)
    }
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    void save(Number(text!.replace(/[$,\s]/g, ''))) // '' → 0, refused like any non-positive price
  }
  const cancel = () => {
    setText(null)
    setError('')
  }

  const edit = () => setText(value == null ? '' : String(value))
  if (text === null && tile)
    return (
      <button type="button" aria-label={`Edit ${name} for ${p.symbol}`} onClick={edit} className="flex min-h-11 min-w-0 flex-col justify-center rounded-lg border border-border px-3 py-1.5 text-left">
        <span className="text-xs text-muted">
          {name === 'stop' ? 'Stop' : 'Target'}
          {value != null && ` · ${away(value, p.markPrice)}`}
        </span>
        <span className={cx('text-[13.5px]', value == null ? 'font-medium text-accent-ink' : 'font-mono text-text tabular-nums')}>{value == null ? `Add a ${name}` : fmtPrice(value)}</span>
      </button>
    )
  if (text === null)
    return (
      <span className={cx('block', className)}>
        <button
          type="button"
          aria-label={`Edit ${name} for ${p.symbol}`}
          onClick={(e) => {
            e.stopPropagation()
            edit()
          }}
          className="rounded-sm underline decoration-border decoration-dotted underline-offset-[3px] transition-colors hover:text-accent-ink hover:decoration-accent"
        >
          {value == null ? 'Add' : fmtPrice(value)}
        </button>
      </span>
    )
  return (
    <span className={cx('block py-0.5', tile && 'col-span-2', className)} onClick={(e) => e.stopPropagation()}>
      <form onSubmit={submit} onKeyDown={(e) => e.key === 'Escape' && cancel()} className="inline-flex items-center gap-1">
        <input
          ref={input}
          autoFocus
          aria-label={`${name === 'stop' ? 'Stop' : 'Target'} for ${p.symbol}`}
          inputMode="decimal"
          autoComplete="off"
          value={text}
          disabled={busy}
          aria-invalid={!!error || undefined}
          onChange={(e) => setText(e.target.value)}
          className="h-7 w-24 pointer-coarse:h-11 pointer-coarse:w-36 pointer-coarse:text-base rounded-md border border-border bg-surface px-2 text-right font-mono text-[12.5px] text-text outline-none focus:border-accent"
        />
        <button type="submit" disabled={busy} aria-label={`Save ${name} for ${p.symbol}`} className="grid size-7 pointer-coarse:size-11 place-items-center rounded-md text-up hover:bg-up/10 disabled:opacity-50">
          <IconCheck size={14} strokeWidth={2.4} />
        </button>
        {value != null && (
          <button type="button" disabled={busy} aria-label={`Clear ${name} for ${p.symbol}`} onClick={() => void save(null)} className="grid size-7 pointer-coarse:size-11 place-items-center rounded-md text-muted hover:bg-surface-2 hover:text-down disabled:opacity-50">
            <IconX size={14} />
          </button>
        )}
      </form>
      {error && (
        <span role="alert" className="mt-1 block max-w-[240px] text-left text-[11.5px] leading-snug whitespace-normal text-down">
          {error}
        </span>
      )}
    </span>
  )
}
