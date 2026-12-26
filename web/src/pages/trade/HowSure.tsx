// The ticket's one optional question: how sure are you that this trade works? One tap, and nothing waits for it.
import { useId, useState } from 'react'
import { cx } from '../../lib/cx'
import { SURE_LEVELS, WORKS, type SureLevel } from '../../lib/sure'

/** The answers in one row: 44 px tall on a phone, and seven of them fit across 375 px. Tapping the chosen one clears it. */
export function SureChips({ value, onChange, label, describedBy, disabled }: { value: number | null; onChange: (v: SureLevel | null) => void; label: string; describedBy?: string; disabled?: boolean }) {
  return (
    <div role="group" aria-label={label} aria-describedby={describedBy} className="grid grid-cols-7 gap-1">
      {SURE_LEVELS.map((p) => (
        <button
          key={p}
          type="button"
          aria-pressed={p === value}
          disabled={disabled}
          onClick={() => onChange(p === value ? null : p)}
          className={cx(
            'h-11 min-w-0 rounded-md border font-mono text-[12.5px] tabular-nums transition-colors disabled:opacity-45 sm:h-8',
            p === value ? 'border-accent bg-accent-soft font-medium text-accent-ink' : 'border-border text-muted hover:border-muted/50 hover:bg-surface-2 hover:text-text',
          )}
        >
          {p}%
        </button>
      ))}
    </div>
  )
}

/** The question for one order. An answer belongs to one symbol and side: `about` changing forgets it. */
export function useHowSure(about: string) {
  const id = useId()
  const [said, setSaid] = useState<{ about: string; pct: SureLevel } | null>(null)
  const pct = said?.about === about ? said.pct : null
  const field = (
    <div>
      <div className="mb-1.5 flex items-baseline justify-between gap-3">
        <span className="label">How sure are you?</span>
        <span className="text-[11.5px] text-muted">Optional</span>
      </div>
      <SureChips label="How sure are you?" describedBy={id} value={pct} onChange={(p) => setSaid(p && { about, pct: p })} />
      <p id={id} className="mt-1.5 text-[12px] leading-snug text-muted">
        The chance that it {WORKS}. Your journal shows later if you were right.
      </p>
    </div>
  )
  return { pct: pct ?? undefined, field, reset: () => setSaid(null) }
}
