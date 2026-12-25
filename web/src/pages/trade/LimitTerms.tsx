// What a resting order takes besides its price: how long it works (shared with a staged entry), and a second order it is
// paired with, of which the first to fill cancels the other.
import { useId, useState } from 'react'
import { IconPlus, IconX } from '../../components/ui/icons'
import { Input, Select } from '../../components/ui/Input'
import { cx } from '../../lib/cx'
import { fmtPct } from '../../lib/format'
import type { AlertRequest, Side } from '../../lib/types'
import { checkTicket, MIN_NOTIONAL } from './util'

const DAY = 86_400_000
const DAYS = [1, 7, 30]

/** `field` is what to mount; `expiresAt()` is read when the order is sent, so "1 day" starts then. */
export function useExpiry() {
  const id = useId()
  const [until, setUntil] = useState('') // '' = until cancelled, a number of days, or 'at'
  const [at, setAt] = useState('')
  const ms = until === 'at' ? Date.parse(at) - Date.now() : 0 // a datetime-local value is local time
  const error = until !== 'at' || (ms >= 2 * 60_000 && ms <= 365 * DAY) ? undefined : at ? 'Pick a time from two minutes to a year ahead.' : 'Pick a time.'
  const field = (
    <div>
      <label htmlFor={id} className="label mb-1.5 block">
        Good for
      </label>
      <div className={cx('grid gap-2', until === 'at' && 'sm:grid-cols-2 lg:grid-cols-1')}>
        <Select id={id} value={until} onChange={(e) => setUntil(e.target.value)} className="h-11 sm:h-10">
          <option value="">Until cancelled</option>
          {DAYS.map((d) => (
            <option key={d} value={d}>
              {d === 1 ? '1 day' : `${d} days`}
            </option>
          ))}
          <option value="at">Until a time…</option>
        </Select>
        {until === 'at' && (
          <Input
            type="datetime-local"
            aria-label="Expires at, your local time"
            value={at}
            onChange={(e) => setAt(e.target.value)}
            aria-invalid={(!!error && at !== '') || undefined}
            aria-describedby={`${id}-hint`}
            className="h-11 sm:h-10"
          />
        )}
      </div>
      {(until !== '' || error) && (
        <p id={`${id}-hint`} className={cx('mt-1.5 text-[12px]', error && at ? 'text-down' : 'text-muted')}>
          {error ?? 'Not filled by then, it ends without a trade.'}
        </p>
      )}
    </div>
  )
  return {
    field,
    error,
    expiresAt: () => (until === '' ? undefined : new Date(until === 'at' ? at : Date.now() + Number(until) * DAY).toISOString()),
    reset: () => (setUntil(''), setAt('')),
  }
}

const BLANK = { price: '', stop: '', take: '' }
const optional = (s: string) => (s.trim() === '' ? null : Number(s))

/**
 * The other order of a one-cancels-other pair: the ticket's side and size at a second price, with a stop and a target of
 * its own ("the dip at 140, or the breakout at 160"). `order` is null while there is none to send.
 */
export function usePair({ side, price, first, posQty }: { side: Side; price: number; first: number; posQty: number }) {
  const id = useId()
  const [open, setOpen] = useState(false)
  const [text, setText] = useState(BLANK)
  const trigger = Number(text.price), stop = optional(text.stop), take = optional(text.take)
  const given = trigger > 0 && trigger !== price && trigger !== first
  const levels = checkTicket({ side, amount: MIN_NOTIONAL, price: given ? trigger : 0, posQty, buyingPower: Infinity, stop, take })
  const errors = { price: text.price !== '' && !given ? 'Set another price, above or below the latest.' : undefined, stop: levels.stop, take: levels.take }
  const order: Pick<AlertRequest, 'op' | 'price' | 'stopLoss' | 'takeProfit'> | null =
    open && given && !errors.stop && !errors.take ? { op: trigger < price ? 'below' : 'above', price: trigger, stopLoss: stop ?? undefined, takeProfit: take ?? undefined } : null
  const reset = () => (setOpen(false), setText(BLANK))
  const field = !open ? (
    <button
      type="button"
      onClick={() => setOpen(true)}
      className="flex min-h-11 w-full items-center gap-2 rounded-lg border border-dashed border-border px-3 text-left text-[12.5px] text-muted transition-colors hover:border-muted/50 hover:bg-surface-2 hover:text-text"
    >
      <IconPlus size={14} className="shrink-0" /> Or at a second price; the first to fill cancels the other
    </button>
  ) : (
    <fieldset className="min-w-0 rounded-lg border border-border px-3 pb-3">
      <legend className="label px-1">Or at a second price</legend>
      <div className="grid grid-cols-[repeat(3,minmax(0,1fr))_44px] items-end gap-2">
        {(['price', 'stop', 'take'] as const).map((k) => (
          <div key={k} className="min-w-0">
            <label htmlFor={`${id}-${k}`} className="mb-1 block text-[12px] text-muted">
              {{ price: 'Trigger', stop: 'Its stop', take: 'Its target' }[k]}
            </label>
            <Input
              id={`${id}-${k}`}
              type="number"
              inputMode="decimal"
              min={0}
              step="any"
              placeholder={k === 'price' ? '' : 'None'}
              value={text[k]}
              onChange={(e) => setText({ ...text, [k]: e.target.value })}
              aria-invalid={!!errors[k] || undefined}
              aria-describedby={`${id}-hint`}
              className="h-11 px-2 font-mono text-[13px] tabular-nums sm:h-10"
            />
          </div>
        ))}
        <button type="button" aria-label="Remove the second price" onClick={reset} className="grid size-11 place-items-center rounded-lg text-muted transition-colors hover:bg-surface-2 hover:text-text">
          <IconX size={15} />
        </button>
      </div>
      <p id={`${id}-hint`} className={cx('mt-1.5 text-[12px] leading-snug', errors.price || errors.stop || errors.take ? 'text-down' : 'text-muted')}>
        {errors.price ?? errors.stop ?? errors.take ?? `${given ? `${fmtPct((trigger / price - 1) * 100, { sign: true, decimals: 1 })} from the latest. ` : ''}Same side, size, exits and expiry. The first to fill cancels the other.`}
      </p>
    </fieldset>
  )
  return { field, order, error: open && !order, reset }
}
