// The pre-trade check as the user reads it: what an order breaks of their own rules, the reminders they can tick, and what
// that means for the button under it. The server holds every order to the rules again when it fills.
import { useEffect, useId, useRef, useState } from 'react'
import { Badge } from '../../components/ui/Badge'
import { cx } from '../../lib/cx'
import { plan, type CheckRequest, type OrderCheck } from '../../lib/plan'
import { usePortfolio } from '../../lib/portfolio'
import { usePoll } from '../../lib/usePoll'

/** Whether the confirm button may send, and the reminders to send as the order's `accept`. */
export type Gate = { blocked: boolean; accept?: string[] }
export const openGate: Gate = { blocked: false }

/** `value`, once it has stayed the same for `ms`: a request per pause in typing, not per key. */
export function useSettled(value: string, ms = 350) {
  const [settled, setSettled] = useState(value)
  useEffect(() => {
    const t = setTimeout(() => setSettled(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return settled
}

/**
 * Checks `order` (null = nothing to check yet) as it changes, after every fill, and every 30 s. `later` is an order that
 * waits for its price: it is checked when it fills, so nothing holds up placing it.
 */
export function RuleCheck({ order, later = false, onGate }: { order: CheckRequest | null; later?: boolean; onGate: (g: Gate) => void }) {
  const { portfolio } = usePortfolio()
  const key = order ? JSON.stringify(order) : ''
  const asked = useSettled(key)
  const [got, setGot] = useState<OrderCheck | null>(null)
  const [failed, setFailed] = useState(false)
  const [ticked, setTicked] = useState<{ key: string; rules: string[] }>({ key: '', rules: [] })
  const run = useRef(0)
  const group = useId()

  async function check() {
    const n = ++run.current
    try {
      const verdict = await plan.check(JSON.parse(asked) as CheckRequest)
      if (n !== run.current) return
      setGot(verdict)
      setFailed(false)
    } catch {
      if (n !== run.current) return
      setGot(null)
      setFailed(true)
    }
  }
  usePoll(check, 30_000, asked !== '', `${asked} ${portfolio?.revision ?? ''}`)
  useEffect(() => {
    if (asked !== '') return
    run.current++ // an answer still on its way is for an order that is gone
    setGot(null)
    setFailed(false)
  }, [asked])

  // A tick is for the order it was read under: another size or stop asks again.
  const accept = ticked.key === key ? ticked.rules : []
  const lines = order ? (got?.lines ?? []) : []
  const blocked = !later && (lines.some((l) => l.level === 'blocked') || lines.some((l) => l.tick && !accept.includes(l.key)))
  const accepted = lines.filter((l) => l.tick && accept.includes(l.key)).map((l) => l.key).join()
  useEffect(() => {
    onGate({ blocked, accept: accepted ? accepted.split(',') : undefined })
  }, [blocked, accepted, onGate])

  const stops = lines.filter((l) => l.level === 'blocked')
  const careful = lines.filter((l) => l.level === 'careful')
  const unknown = lines.filter((l) => l.level === 'unknown')
  const fine = lines.filter((l) => l.level === 'ok')
  const toTick = careful.filter((l) => l.tick)

  if (!order) return null
  return (
    <div className="space-y-2" aria-busy={asked !== key || undefined}>
      <div role="status" className="space-y-2">
        {failed && (
          <p className="text-[12.5px] leading-snug text-muted">
            Your rules couldn’t be checked just now. The server still holds the order to them.{' '}
            <button type="button" onClick={() => void check()} className="font-medium text-accent-ink underline underline-offset-2">
              Check again
            </button>
          </p>
        )}
        {stops.length > 0 && (
          <div className="rounded-lg border border-down/40 bg-down/5 px-3 py-2.5">
            <Badge tone="down">{later ? 'Would be blocked' : 'Blocked'}</Badge>
            <ul className="mt-1.5 space-y-1 text-[13px] leading-snug text-text">
              {stops.map((l) => (
                <li key={l.key}>{l.text}</li>
              ))}
            </ul>
          </div>
        )}
        {careful.length > 0 && (
          <div className="rounded-lg border border-accent/45 bg-accent-soft/60 px-3 py-2.5">
            <Badge tone="accent">Careful</Badge>
            <ul className="mt-1.5 text-[13px] leading-snug text-text">
              {careful.map((l) =>
                l.tick && !later ? (
                  <li key={l.key}>
                    <label className="flex min-h-11 cursor-pointer items-center gap-3 py-1">
                      <input
                        type="checkbox"
                        checked={accept.includes(l.key)}
                        aria-describedby={`${group}-tick`}
                        onChange={(e) => setTicked({ key, rules: e.target.checked ? [...accept, l.key] : accept.filter((k) => k !== l.key) })}
                        className="size-5 shrink-0 accent-accent"
                      />
                      <span>{l.text}</span>
                    </label>
                  </li>
                ) : (
                  <li key={l.key} className="py-0.5">
                    {l.text}
                  </li>
                ),
              )}
            </ul>
            {toTick.length > 0 && !later && stops.length === 0 && (
              <p id={`${group}-tick`} className="mt-1 text-[12px] text-muted">
                Your own reminder. Tick {toTick.length === 1 ? 'it' : 'each one'} to go on anyway; it is kept with the trade.
              </p>
            )}
          </div>
        )}
        {later && stops.length + toTick.length > 0 && <p className="text-[12px] leading-snug text-muted">You can place it. It is checked again when it fills, and a “stop me” rule would refuse it then.</p>}
      </div>
      {(fine.length > 0 || unknown.length > 0) && (
        <details className="group text-[12.5px] text-muted">
          <summary className="flex min-h-11 cursor-pointer items-center gap-2 rounded-md">
            <span aria-hidden="true" className="transition-transform group-open:rotate-90">
              ›
            </span>
            {[fine.length > 0 && `${fine.length} of your rules ${fine.length === 1 ? 'is' : 'are'} fine`, unknown.length > 0 && `${unknown.length} couldn’t be checked`].filter(Boolean).join(' · ')}
          </summary>
          <ul className="space-y-1 pt-1 pl-4 leading-snug">
            {[...unknown, ...fine].map((l) => (
              <li key={l.key} className={cx(l.level === 'unknown' && 'text-text')}>
                {l.text}
              </li>
            ))}
          </ul>
        </details>
      )}
    </div>
  )
}
