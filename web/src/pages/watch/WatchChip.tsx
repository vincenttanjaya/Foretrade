import { useId, useState } from 'react'
import { Link } from 'react-router'
import { Button } from '../../components/ui/Button'
import { IconChevron } from '../../components/ui/icons'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtPct, fmtQty } from '../../lib/format'
import { positionWatch, type WatchedPosition } from '../../lib/positionWatch'
import { when } from '../../lib/today'

const DOT = { danger: 'bg-down', careful: 'bg-accent', unseen: 'border-2 border-muted', watching: 'bg-up' }

/** "2 things to look at", "Can't see it", "Nothing to say". */
function summary(w: WatchedPosition) {
  if (w.status === 'unseen') return "Can't tell how close it is"
  const n = w.notes.length
  return n === 0 ? 'Nothing to say' : n === 1 ? '1 thing to look at' : `${n} things to look at`
}

const SNOOZE = [
  { hours: 1, label: '1 hour' },
  { hours: 8, label: '8 hours' },
  { hours: 24, label: '1 day' },
]

/** How the position watch sees one position, and quiet about it. `w` undefined: it has not looked at it yet. */
export function WatchChip({ w, onChange, className }: { w: WatchedPosition | undefined; onChange: (w: WatchedPosition) => void; className?: string }) {
  const id = useId()
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  if (!w) return <p className={cx('px-3 py-2.5 text-[12.5px] text-muted', className)}>Watch: it has not looked at this position yet.</p>

  const name = `${w.account === 'real' ? 'real' : 'paper'} ${w.symbol} ${w.side}${w.leverage ? ` ${fmtQty(w.leverage)}×` : ''}`
  async function snooze(hours: number) {
    setBusy(true)
    setError('')
    try {
      onChange(await positionWatch.snooze(w!.id, hours))
    } catch (err) {
      setError(errorMessage(err, 'That could not be saved. Please try again.'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className={cx('rounded-lg border', w.status === 'danger' ? 'border-down/40' : 'border-border', className)}>
      <button
        type="button"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen(!open)}
        className="flex min-h-11 w-full items-center gap-2 rounded-lg px-3 py-2 text-left text-[12.5px] transition-colors hover:bg-surface-2"
      >
        <span aria-hidden="true" className={cx('size-2 shrink-0 rounded-full', DOT[w.status])} />
        <span className="min-w-0 flex-1">
          <span className="text-muted">Watch:</span>{' '}
          <span className={cx('font-medium', w.status === 'danger' ? 'text-down' : 'text-text')}>{summary(w)}</span>
          {w.snoozedUntil && <span className="text-muted"> · quiet until {when(w.snoozedUntil)}</span>}
          {' '}
          <span className="sr-only">for {name}</span>
        </span>
        <IconChevron size={14} className={cx('shrink-0 text-muted transition-transform duration-150', open ? '-rotate-90' : 'rotate-90')} />
      </button>
      <div id={id} hidden={!open} className="space-y-3 border-t border-border px-3 py-3 text-[13px] leading-relaxed">
        {w.notes.length > 0 ? (
          <ul className="space-y-2.5">
            {w.notes.map((n) => (
              <li key={n.check}>
                <span className="block font-medium text-text">{n.text}</span>
                <span className="text-muted">{n.about}</span>
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-muted">
            {w.awayPct == null ? 'No price liquidates it on its own.' : `${fmtPct(w.awayPct, { decimals: 1 })} from its liquidation.`} None of your checks has anything to say.
          </p>
        )}
        {w.normalDayPct != null && w.awayPct != null && w.notes.every((n) => n.check !== 'liquidation') && (
          <p className="text-muted">On a normal day {w.symbol} moves {fmtPct(w.normalDayPct, { decimals: 1 })}.</p>
        )}
        <div>
          {w.snoozedUntil ? (
            <Button variant="secondary" className="min-h-11" loading={busy} onClick={() => snooze(0)}>
              Speak up again
            </Button>
          ) : (
            <div role="group" aria-label={`Quiet about ${name}`} className="flex flex-wrap items-center gap-2">
              <span className="text-muted">Quiet for</span>
              {SNOOZE.map((x) => (
                <Button key={x.hours} variant="secondary" size="sm" className="min-h-11" disabled={busy} onClick={() => snooze(x.hours)}>
                  {x.label}
                </Button>
              ))}
            </div>
          )}
          <p className="mt-2 text-[12.5px] text-muted">
            {w.snoozedUntil ? 'Until then only a liquidation closer than when you asked gets through.' : 'A liquidation that comes closer still gets through.'}{' '}
            <Link to="/account#position-watch" className="tap text-accent-ink underline underline-offset-2">
              What it speaks up about
            </Link>
          </p>
          {error && (
            <p role="alert" className="mt-2 text-[12.5px] text-down">
              {error}
            </p>
          )}
        </div>
      </div>
    </div>
  )
}
