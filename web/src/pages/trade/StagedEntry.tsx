// The ticket's "Steps" order: one position built from a first price to a last one, for buying a good company while it is
// sold off (or a short, the other way up). The API works out every step on the account as it stands; nothing is placed
// until that preview is on screen for exactly what is typed.
import { useEffect, useId, useState, type FormEvent, type ReactNode } from 'react'
import { useToast } from '../../components/toast'
import { Button } from '../../components/ui/Button'
import { IconAlert } from '../../components/ui/icons'
import { Input, Select } from '../../components/ui/Input'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { exitsApi, type StagedPlan, type StagedPreview } from '../../lib/exits'
import { fmtPct, fmtPrice, fmtUsd } from '../../lib/format'
import { usePortfolio } from '../../lib/portfolio'
import { alreadySent, useRetryId } from '../../lib/retryId'
import type { PerpTerms, Side } from '../../lib/types'
import { RuleCheck } from '../plan/RuleCheck'
import { Affix, Choice, useTicketExits } from './ExitsFields'
import { useHowSure } from './HowSure'
import { useExpiry } from './LimitTerms'
import { LeverageSlider } from './PerpTicket'
import { MIN_NOTIONAL, roundPrice } from './util'

const MAX_STEPS = 10
const noGate = () => {} // steps wait for their price: the rules are held to when each fills, so nothing blocks the button

export function StagedEntry({
  symbol,
  price,
  tabs,
  side,
  onSide,
  leverage,
  onLeverage,
  terms,
  onPlaced,
}: {
  symbol: string
  price: number // 0 until known
  tabs: ReactNode // the ticket's order types
  side: Side
  onSide: (s: Side) => void
  leverage: number
  onLeverage: (v: number) => void
  terms: PerpTerms | undefined // on perp exchange rules, once known
  onPlaced: () => void
}) {
  const { portfolio, refresh } = usePortfolio()
  const { toast } = useToast()
  const retry = useRetryId()
  const expiry = useExpiry()
  const sure = useHowSure(`${symbol} ${side}`)
  const id = useId()
  const dir = side === 'buy' ? 1 : -1
  const [now, setNow] = useState(true)
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')
  const [steps, setSteps] = useState(4)
  const [rising, setRising] = useState(false)
  const [size, setSize] = useState('')
  const [stop, setStop] = useState('')
  const [busy, setBusy] = useState(false)
  const [seen, setSeen] = useState<{ key: string; preview?: StagedPreview; error?: string } | null>(null)

  const perp = portfolio?.mode === 'perp'
  const opens = portfolio != null && !portfolio.positions.some((p) => p.symbol === symbol) // steps into a position add to it
  const first = now ? price : Number(from)
  const last = Number(to)
  const stopAt = stop.trim() === '' ? null : Number(stop)
  const full = seen?.preview?.steps.findLast((s) => s.qty !== 0) // the position once every step that can has filled
  const exits = useTicketExits({ symbol, side, price: first > 0 ? first : 0, after: full?.qty ?? 0, entry: full?.avgPrice ?? (first + last) / 2, stop: stopAt })
  const better = dir > 0 ? 'below' : 'above'
  const errors = {
    from: !now && from !== '' && !(first > 0 && dir * (price - first) > 0) ? `Set this ${better} ${fmtPrice(price)}, or start now.` : '',
    to: to !== '' && !(last > 0 && dir * (first - last) > 0) ? `Set this ${better} the first step.` : '',
    size: size !== '' && !(Number(size) >= MIN_NOTIONAL * steps) ? `At least ${fmtUsd(MIN_NOTIONAL * steps, { decimals: 0 })} for ${steps} steps.` : '',
    stop: stopAt != null && !(stopAt > 0 && dir * (last - stopAt) > 0) ? `Set this ${better} the last step, or it closes the position first.` : '',
  }
  const filled = price > 0 && to !== '' && size !== '' && (now || from !== '') && portfolio != null && (!perp || terms != null)
  const plan: StagedPlan | null =
    filled && !Object.values(errors).some(Boolean) && !exits.error
      ? {
          symbol, side, to: last, steps, notional: Number(size),
          ...(now ? { now: true } : { from: first }),
          ...(rising && { weighting: 'rising' as const }),
          ...(perp && { leverage }),
          ...(stopAt != null && { stopLoss: stopAt }),
          ...(exits.plan && { exits: exits.plan }),
        }
      : null
  const key = plan ? JSON.stringify(plan) : ''

  // Again with every portfolio poll: the account and the price it was worked out on have moved.
  useEffect(() => {
    if (!key) return
    const ctrl = new AbortController()
    const timer = setTimeout(() => {
      exitsApi
        .previewSteps(JSON.parse(key) as StagedPlan, ctrl.signal)
        .then(({ preview }) => setSeen({ key, preview }))
        .catch((err) => {
          if (!ctrl.signal.aborted) setSeen({ key, error: errorMessage(err, 'Could not work out the steps. Please try again.') })
        })
    }, 350)
    return () => {
      clearTimeout(timer)
      ctrl.abort()
    }
  }, [key, portfolio])

  const current = key !== '' && seen?.key === key
  const preview = key ? seen?.preview : undefined
  const ready = current && preview != null && !expiry.error
  const fills = preview?.steps.filter((s) => s.status === 'ok') ?? []
  const total = fills.reduce((a, s) => a + s.notional, 0)

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!ready || busy || !plan) return
    setBusy(true)
    const done = () => {
      retry.answered()
      setSize('')
      exits.reset()
      expiry.reset()
      sure.reset()
      onPlaced()
    }
    try {
      const { trade, alerts } = await exitsApi.placeSteps({ ...plan, expiresAt: expiry.expiresAt(), sure: opens ? sure.pct : undefined, source: 'ticket', proposalId: retry.next(`steps ${side} ${symbol}`) })
      toast(`${trade ? `Step 1 filled at ${fmtPrice(trade.price)}, ` : ''}${alerts.length} ${alerts.length === 1 ? 'step waits' : 'steps wait'} (paper).`)
      done()
    } catch (err) {
      if (alreadySent(err)) {
        toast('Your first try did go through, so the steps were not placed twice.')
        done()
      } else {
        retry.answered(err)
        toast(errorMessage(err, 'The steps were not placed. Please try again.'), 'error')
      }
    } finally {
      void refresh()
      setBusy(false)
    }
  }

  const field = (label: string, name: string, value: string, onChange: (v: string) => void, error: string, hint?: ReactNode) => (
    <div className="min-w-0">
      <label htmlFor={`${id}-${name}`} className="label mb-1.5 block">
        {label}
      </label>
      <span className="relative block">
        <Affix className="left-3">$</Affix>
        <Input
          id={`${id}-${name}`}
          type="number"
          inputMode="decimal"
          min={0}
          step="any"
          placeholder={name === 'stop' ? 'Optional' : undefined}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          aria-invalid={!!error || undefined}
          aria-describedby={error ? `${id}-${name}-error` : undefined}
          className="h-11 pl-7 font-mono tabular-nums sm:h-10"
        />
      </span>
      {error ? (
        <p id={`${id}-${name}-error`} className="mt-1 text-[12px] leading-snug text-down">
          {error}
        </p>
      ) : (
        hint
      )}
    </div>
  )

  return (
    <form onSubmit={submit} noValidate className="space-y-4 p-4">
      {tabs}
      <p className="text-[12.5px] leading-snug text-muted">Build one position in parts while the price moves against you. You see the average {perp ? 'and the liquidation price after each step' : 'after each step and what the stop would cost'} before anything is placed.</p>
      <Choice
        label="Direction"
        value={side}
        onChange={onSide}
        items={[
          { value: 'buy', label: 'Buy on the way down' },
          { value: 'sell', label: 'Short on the way up' },
        ]}
      />
      {terms && <LeverageSlider value={leverage} terms={terms} onChange={onLeverage} />}

      <div>
        <span className="label mb-1.5 block">First step</span>
        <Choice
          label="First step"
          value={now ? 'now' : 'at'}
          onChange={(v) => {
            setNow(v === 'now')
            if (v === 'at' && !from && price > 0) setFrom(String(roundPrice(price * (1 - dir * 0.02))))
          }}
          items={[
            { value: 'now', label: price > 0 ? `Now, about ${fmtPrice(price)}` : 'Now' },
            { value: 'at', label: 'At a price' },
          ]}
        />
      </div>
      <div className="grid grid-cols-2 gap-3">
        {!now && field('First price', 'from', from, setFrom, errors.from)}
        <div className={cx('min-w-0', now && 'col-span-2')}>
          {field('Last price', 'to', to, setTo, errors.to, first > 0 && last > 0 ? <p className="mt-1 text-[12px] text-muted">{fmtPct((last / first - 1) * 100, { sign: true, decimals: 1 })} from the first</p> : undefined)}
        </div>
      </div>
      <div role="group" aria-label="Last price, percent from the price now" className="-mt-2 grid grid-cols-4 gap-2">
        {[5, 10, 20, 30].map((p) => (
          <button
            key={p}
            type="button"
            disabled={!(price > 0)}
            onClick={() => setTo(String(roundPrice(price * (1 - (dir * p) / 100))))}
            className="h-11 rounded-md border border-border font-mono text-[12px] text-muted transition-colors hover:border-muted/50 hover:bg-surface-2 hover:text-text disabled:opacity-45 sm:h-8"
          >
            {dir > 0 ? '−' : '+'}
            {p}%
          </button>
        ))}
      </div>
      <div className="grid grid-cols-2 gap-3">
        <div>
          <label htmlFor={`${id}-steps`} className="label mb-1.5 block">
            Steps
          </label>
          <Select id={`${id}-steps`} value={steps} onChange={(e) => setSteps(Number(e.target.value))} className="h-11 sm:h-10">
            {Array.from({ length: MAX_STEPS - 1 }, (_, i) => (
              <option key={i} value={i + 2}>
                {i + 2}
              </option>
            ))}
          </Select>
        </div>
        <div>
          <label htmlFor={`${id}-weights`} className="label mb-1.5 block">
            Each step
          </label>
          <Select id={`${id}-weights`} value={rising ? 'rising' : 'equal'} onChange={(e) => setRising(e.target.value === 'rising')} className="h-11 sm:h-10">
            <option value="equal">Same size</option>
            <option value="rising">Larger each time</option>
          </Select>
        </div>
        {field('Total size (USD)', 'size', size, setSize, errors.size)}
        {field('Stop loss', 'stop', stop, setStop, errors.stop)}
      </div>
      {exits.field}
      {expiry.field}

      {preview && <Preview preview={preview} perp={perp} stale={!current} stop={stopAt} />}
      {plan && total > 0 && (
        <section aria-label="Your rules, for the whole position" className="space-y-1.5">
          <span className="label block">Your rules, with every step filled</span>
          <RuleCheck
            later
            onGate={noGate}
            order={{
              symbol,
              side,
              notional: Math.round(total * 100) / 100,
              price: roundPrice(total / fills.reduce((a, s) => a + s.notional / s.price, 0)), // what the steps cost on average
              ...(stopAt != null && { stopLoss: stopAt }),
              ...(exits.levels.take != null && { takeProfit: exits.levels.take }),
              ...(perp && { leverage }),
            }}
          />
        </section>
      )}
      {current && seen.error && (
        <p role="alert" className="text-[12.5px] text-down">
          {seen.error}
        </p>
      )}

      {opens && sure.field}

      <div>
        <Button type="submit" size="lg" className="w-full" loading={busy} disabled={!ready}>
          {plan ? `Place ${steps} steps · ${fmtUsd(plan.notional, { decimals: 0 })} (paper)` : 'Place steps (paper)'}
        </Button>
        <p className="mt-2 text-center text-[11.5px] leading-snug text-muted">
          {key && !current ? 'Working out the steps…' : `Each step fills at market once ${symbol} trades at its price, checked every 15 s. If the position closes, the steps still waiting are cancelled.`}
        </p>
      </div>
    </form>
  )
}

/** Each step with the position it would leave, then what the stop costs and what to know before placing it. */
function Preview({ preview: v, perp, stale, stop }: { preview: StagedPreview; perp: boolean; stale: boolean; stop: number | null }) {
  const cell = 'py-1.5 text-right font-mono tabular-nums'
  return (
    <section aria-label="What each step does" aria-busy={stale || undefined} className={cx('space-y-2.5 rounded-lg bg-surface-2 px-3 py-2.5 transition-opacity', stale && 'opacity-55')}>
      <table className="w-full text-[12.5px]">
        <thead>
          <tr className="text-left text-[11.5px] text-muted">
            <th className="pb-1 font-medium">Step</th>
            <th className="pb-1 text-right font-medium">Avg entry, total</th>
            {perp && <th className="pb-1 text-right font-medium">Est. liq., margin</th>}
          </tr>
        </thead>
        <tbody>
          {v.steps.map((s) => (
            <tr key={s.n} className="border-t border-border align-top">
              <th scope="row" className="py-1.5 text-left font-mono font-normal whitespace-nowrap text-text tabular-nums">
                <span className="inline-block w-4 text-muted">{s.n}</span>
                {fmtPrice(s.price)}
                <span className="block pl-4 text-[11.5px] text-muted">
                  {fmtUsd(s.notional, { decimals: 0 })}
                  {s.now && ' now'}
                </span>
              </th>
              {s.status === 'liquidated' ? (
                <td colSpan={2} className="py-1.5 text-right text-down">
                  after liquidation
                </td>
              ) : (
                <>
                  <td className={cell}>
                    {s.avgPrice > 0 ? fmtPrice(s.avgPrice) : '—'}
                    <span className={cx('block text-[11.5px]', s.status === 'no_margin' ? 'text-down' : 'text-muted')}>
                      {s.status === 'no_margin' ? 'step refused' : fmtUsd(s.value, { decimals: 0 })}
                    </span>
                  </td>
                  {perp && (
                    <td className={cell}>
                      {fmtPrice(s.liquidationPrice)}
                      <span className="block text-[11.5px] text-muted">{fmtUsd(s.margin, { decimals: 0 })}</span>
                    </td>
                  )}
                </>
              )}
            </tr>
          ))}
        </tbody>
      </table>
      <p className="text-[12.5px] leading-snug text-text">
        {stop == null
          ? 'No stop: add one to see what being wrong would cost.'
          : v.stopPnl != null
            ? `At the stop with every step filled: est. ${fmtUsd(v.stopPnl, { sign: true })}${v.stopPnlPct != null ? ` (${fmtPct(v.stopPnlPct, { sign: true, decimals: 1 })} of the account)` : ''}.`
            : 'The account would not reach the stop.'}
      </p>
      {v.warnings.length > 0 && (
        <ul className="space-y-1.5">
          {v.warnings.map((w) => (
            <li key={w} className="flex gap-2 text-[12.5px] leading-snug text-down">
              <IconAlert size={14} className="mt-0.5 shrink-0" />
              {w}
            </li>
          ))}
        </ul>
      )}
      <p className="text-[11.5px] leading-snug text-muted">Estimates on your account as it is now, with fees and slippage; other prices held still, no funding.</p>
    </section>
  )
}
