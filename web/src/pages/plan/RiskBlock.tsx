// The order ticket's Risk block: today against the daily limit, a size worked out from what the user is willing to lose,
// and the order held against their rules, right above the confirm button.
import { useEffect, useId, useRef, useState } from 'react'
import { Link } from 'react-router'
import { Input } from '../../components/ui/Input'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtPct, fmtPrice, fmtUsd } from '../../lib/format'
import { plan, type CheckRequest, type PlanToday, type SizeAnswer, type SizeRequest } from '../../lib/plan'
import { usePortfolio } from '../../lib/portfolio'
import type { Side } from '../../lib/types'
import { usePoll } from '../../lib/usePoll'
import { RuleCheck, useSettled, type Gate } from './RuleCheck'

const cents = (x: number) => fmtUsd(x, { decimals: Math.abs(x) >= 100 ? 0 : 2 })
const positive = (x: number | null | undefined) => (x != null && x > 0 && Number.isFinite(x) ? x : undefined)

/** The paper account against its rules, read again after every fill; null until known (or on an API without rules). */
export function usePlanToday() {
  const { portfolio } = usePortfolio()
  const [today, setToday] = useState<PlanToday | null>(null)
  const run = useRef(0)
  usePoll(
    () => {
      const n = ++run.current
      return plan.today().then(
        (t) => n === run.current && setToday(t),
        () => {}, // the last reading stays; the next poll retries
      )
    },
    60_000,
    true,
    portfolio?.revision ?? 0,
  )
  return today
}

/** "17:00", or "Mon 17:00" on another day, in the browser's time. */
export function clock(iso: string) {
  const d = new Date(iso)
  const time = d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' })
  return d.toDateString() === new Date().toDateString() ? time : `${d.toLocaleDateString('en-US', { weekday: 'short' })} ${time}`
}

/** Today's P&L against the daily limit, only while one is set (or a cool-down runs). */
export function DayLimitBanner({ today }: { today: PlanToday | null }) {
  if (!today) return null
  const { pnl, limitUsd, hit, mode, endsAt, reachedAt } = today.day
  const recovered = !!reachedAt && pnl != null && limitUsd != null && -pnl < limitUsd
  if (!mode && !today.coolDownUntil) return null
  const used = pnl != null && limitUsd ? Math.min(Math.max(-pnl / limitUsd, 0), 1) : 0
  return (
    <div className={cx('rounded-lg px-3 py-2 text-[12.5px] leading-snug', hit ? 'bg-down/10 text-down' : 'bg-surface-2 text-muted')}>
      {mode && pnl == null && <p>{hit && reachedAt ? `You reached your daily limit at ${clock(reachedAt)}. It stays reached until ${clock(endsAt)}.` : 'Today’s P&L couldn’t be worked out, so your daily limit isn’t checked right now.'}</p>}
      {mode && pnl != null && limitUsd != null && (
        <>
          <p className="flex flex-wrap items-baseline justify-between gap-x-3">
            <span>
              Today{' '}
              <span className={cx('font-mono tabular-nums', !hit && 'text-text')}>{fmtUsd(pnl, { sign: true, decimals: Math.abs(pnl) >= 100 ? 0 : 2 })}</span>
              {' of '}
              <span className="font-mono tabular-nums">{cents(-limitUsd)}</span> limit
            </span>
            <span>{hit ? (mode === 'stop' ? `Nothing new until ${clock(endsAt)}` : 'Past your limit') : `${cents(limitUsd + Math.min(pnl, 0))} left`}</span>
          </p>
          {recovered && <p>You reached this limit at {clock(reachedAt)}. It stays reached until your next day, even though you are above it now.</p>}
          <div aria-hidden="true" className="mt-1.5 h-1 overflow-hidden rounded-full bg-border">
            <div className={cx('h-full rounded-full', hit || used >= 0.7 ? 'bg-down' : 'bg-accent')} style={{ width: `${(hit ? 1 : used) * 100}%` }} />
          </div>
        </>
      )}
      {today.coolDownUntil && (
        <p className={cx(mode && 'mt-1.5')}>
          {today.losingStreak} losing trades in a row. Cool-down until {clock(today.coolDownUntil)}.
        </p>
      )}
    </div>
  )
}

/**
 * Self-contained: the ticket passes what is typed and gets back a size (`onNotional`, USD), a stop (`onStop`) and whether
 * the confirm button may send (`onGate`). `price` is a limit order's; `stop` the one the order will carry.
 */
export function RiskBlock({
  symbol,
  side,
  notional,
  stop,
  take,
  price,
  leverage,
  onNotional,
  onStop,
  onGate,
}: {
  symbol: string
  side: Side
  notional: number
  stop: number | null
  take: number | null
  price?: number
  leverage?: number
  onNotional: (usd: number) => void
  onStop: (price: number) => void
  onGate: (g: Gate) => void
}) {
  const id = useId()
  const today = usePlanToday()
  const [risk, setRisk] = useState('')
  const [size, setSize] = useState<SizeAnswer | null>(null)
  const [error, setError] = useState('')
  const filled = useRef<number | null>(null) // the amount this block last filled in: a typed one is never overwritten

  const riskPct = Number(risk)
  const valid = risk.trim() !== '' && riskPct > 0 && riskPct <= 100
  const ask: SizeRequest | null = valid ? { symbol, side, riskPct, entry: positive(price), stopLoss: positive(stop), leverage } : null
  const asked = useSettled(ask ? JSON.stringify(ask) : '')
  const typed = useRef(notional)
  typed.current = notional
  const fill = (usd: number) => {
    filled.current = usd
    onNotional(usd)
  }
  const fillRef = useRef(fill)
  fillRef.current = fill
  useEffect(() => {
    setError('')
    if (!asked) return setSize(null)
    const ctl = new AbortController()
    plan.size(JSON.parse(asked) as SizeRequest, ctl.signal).then(
      (s) => {
        if (ctl.signal.aborted) return
        setSize(s)
        const now = typed.current
        if (s.size && (!(now > 0) || (filled.current != null && Math.abs(now - filled.current) < 0.2))) fillRef.current(s.size.notional)
      },
      (err) => {
        if (ctl.signal.aborted) return
        setSize(null)
        setError(errorMessage(err, 'The size couldn’t be worked out. Please try again.'))
      },
    )
    return () => ctl.abort()
  }, [asked])

  const order: CheckRequest | null =
    notional >= 10 && Number.isFinite(notional)
      ? { symbol, side, notional: Math.round(notional * 100) / 100, price: positive(price), stopLoss: positive(stop), takeProfit: positive(take), leverage }
      : null
  const sized = valid ? size?.size : null

  return (
    <section aria-labelledby={`${id}-title`} className="space-y-2.5 rounded-lg border border-border p-3">
      <div className="flex items-center justify-between gap-3">
        <h3 id={`${id}-title`} className="label">
          Risk
        </h3>
        <Link to="/account/rules" className="-my-2 inline-flex min-h-11 items-center text-[12.5px] font-medium text-accent-ink hover:underline">
          {today && today.rules > 0 ? 'My rules' : 'Set my rules'}
        </Link>
      </div>
      <DayLimitBanner today={today} />
      <div className="flex items-center gap-2.5">
        <label htmlFor={`${id}-risk`} className="text-[13px] text-text">
          Lose at most
        </label>
        <div className="relative w-24">
          <Input
            id={`${id}-risk`}
            type="number"
            inputMode="decimal"
            min={0}
            max={100}
            step="any"
            placeholder="1"
            value={risk}
            onChange={(e) => setRisk(e.target.value)}
            aria-label="Lose at most, in percent of your equity"
            aria-invalid={(risk.trim() !== '' && !valid) || undefined}
            aria-describedby={`${id}-size`}
            className="h-11 pr-7 font-mono tabular-nums"
          />
          <span aria-hidden="true" className="pointer-events-none absolute top-1/2 right-3 -translate-y-1/2 font-mono text-sm text-muted">
            %
          </span>
        </div>
        <span className="text-[13px] text-muted">of equity</span>
      </div>
      <div id={`${id}-size`} role="status" className="space-y-2 text-[12.5px] leading-snug text-muted">
        {risk.trim() === '' && <p>Enter what this trade may cost you, and the size is worked out from your stop.</p>}
        {risk.trim() !== '' && !valid && <p className="text-down">Enter a share over 0% and up to 100%.</p>}
        {error && <p className="text-down">{error}</p>}
        {valid && size && !size.size && (
          <>
            <p>
              Set a stop to size it.
              {size.range && ` ${symbol} moves about ${fmtPct(size.range.pct, { decimals: 1 })} on an average day, so these leave it room:`}
            </p>
            {size.stops.length > 0 && (
              <div className="grid grid-cols-3 gap-2">
                {size.stops.map((s) => (
                  <button
                    key={s.ranges}
                    type="button"
                    onClick={() => onStop(s.price)}
                    aria-label={`Stop at ${fmtPrice(s.price)}, ${s.ranges} average day${s.ranges === 1 ? '’s' : 's’'} range away`}
                    className="flex min-h-11 flex-col items-center justify-center rounded-md border border-border px-1 py-1 text-text transition-colors hover:border-muted/50 hover:bg-surface-2"
                  >
                    <span className="font-mono text-[12.5px] tabular-nums">{fmtPrice(s.price)}</span>
                    <span className="text-[11px] text-muted">
                      {s.ranges}× · {fmtPct(s.pct, { decimals: 1 })}
                    </span>
                  </button>
                ))}
              </div>
            )}
          </>
        )}
        {sized && (
          <>
            <p>
              <span className="font-medium text-text">{cents(sized.notional)}</span> loses <span className="font-medium text-text">{cents(sized.riskUsd)}</span> at your stop
              {sized.costs > 0 && <>, {cents(sized.costs)} of it fees and slippage</>}.
              {sized.margin > 0 && ` Margin ${cents(sized.margin)} at ${sized.leverage}×.`}
              {sized.liquidation != null && ` Est. liquidation ${fmtPrice(sized.liquidation)}.`}
            </p>
            {sized.warning && <p className="text-down">{sized.warning}</p>}
            {Math.abs(notional - sized.notional) >= 0.2 && !(Math.abs(notional - sized.notional) / sized.notional < 1e-3) && (
              <button
                type="button"
                onClick={() => fill(sized.notional)}
                className="min-h-11 rounded-lg border border-border px-3 text-[13px] font-medium text-text transition-colors hover:bg-surface-2"
              >
                Use {cents(sized.notional)} instead
              </button>
            )}
          </>
        )}
      </div>
      <RuleCheck order={order} later={price != null} onGate={onGate} />
    </section>
  )
}
