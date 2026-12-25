// How long a resting order works: until it is cancelled, for some days, or to a time. Shared by the ticket's limit
// order and a staged entry.
import { useId, useState } from 'react'
import { Input, Select } from '../../components/ui/Input'
import { cx } from '../../lib/cx'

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
            aria-invalid={!!error || undefined}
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
