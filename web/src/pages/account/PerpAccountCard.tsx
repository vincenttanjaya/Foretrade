// The Account page's parts for paper accounts on perp exchange rules (contract "Perp accounts").
import { useEffect, useState } from 'react'
import { Card, CardHeader } from '../../components/ui/Card'
import { PriceChange } from '../../components/ui/PriceChange'
import { api } from '../../lib/api'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtDate, fmtPct, fmtPrice, fmtQty } from '../../lib/format'
import { usePerpRules } from '../../lib/perp'
import type { AccountMode, PerpAccount, PerpCashEntry, Portfolio } from '../../lib/types'
import { PerpEstimates } from '../trade/PerpTicket'

/** From this margin ratio on, the account counts as close to liquidation (100%). */
const NEAR = 70

/** The hero's bar: how much of the collateral the maintenance margin takes. */
export function MarginRatio({ perp }: { perp: PerpAccount }) {
  const pct = perp.marginRatioPct
  const near = pct != null && pct >= NEAR
  const paused = perp.liquidationPaused != null
  return (
    <>
      <div className="flex items-baseline justify-between gap-3 text-[12.5px]">
        <span className="label text-ink-fg/60">Margin ratio</span>
        <span className="font-mono text-ink-fg/80 tabular-nums">{pct == null ? 'Nothing open' : `${fmtPct(pct, { decimals: 1 })} · ${paused ? 'liquidation paused' : 'liquidated at 100%'}`}</span>
      </div>
      <div
        role="meter"
        aria-label="Margin ratio"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.min(100, Math.round(pct ?? 0))}
        className="mt-2 h-1.5 overflow-hidden rounded-full bg-ink-fg/12"
      >
        <div
          className={cx('h-full rounded-full transition-[width] duration-500', near ? 'bg-[#F87171] dark:bg-[#DC2626]' : 'bg-accent')}
          style={{ width: `${Math.min(100, pct ?? 0)}%` }}
        />
      </div>
      {paused && <p className="mt-3 text-[13px] leading-relaxed text-ink-fg/80">A price is missing or old, so this ratio may be wrong. See “Margin and funding” below.</p>}
      {near && !paused && (
        <p role="alert" className="mt-3 text-[13px] leading-relaxed text-[#F87171] dark:text-[#DC2626]">
          Close to liquidation. At 100% every position is closed at the market price. Reduce or close a position to lower the ratio.
        </p>
      )}
    </>
  )
}

/** The rules in short, funding with its latest payments, and what could not be charged or checked. */
export function PerpAccountCard({ portfolio: p }: { portfolio: Portfolio }) {
  const rules = usePerpRules(true)
  const perp = p.perp!
  return (
    <Card className="mt-6">
      <CardHeader label="Perp exchange rules" title="Margin and funding" />
      <div className="space-y-3 px-5 pb-5 text-[13px] leading-relaxed text-muted">
        <p>
          This paper account follows rules modelled on PopDEX: one shared margin for every position, a {fmtPct(perp.feeRate * 100, { decimals: 3 })} fee and hourly
          funding.{rules && ` Its margin terms here are of ${fmtDate(rules.asOf)}.`} Nothing connects to the exchange. Margin is checked every 15 s here, and a real venue checks all the time.
        </p>
        <p className="text-text">
          Funding since the reset: <PriceChange value={perp.funding} kind="usd" className="text-[13px]" />
          <span className="text-muted"> at PopDEX’s hourly rates, or Hyperliquid’s as an estimate where PopDEX has none</span>
        </p>
        {perp.fundingMissedHours > 0 && (
          <p>
            {perp.fundingMissedHours} position-{perp.fundingMissedHours === 1 ? 'hour' : 'hours'} had no rate or came more than 7 days late, so no funding was charged for{' '}
            {perp.fundingMissedHours === 1 ? 'it' : 'them'}.
          </p>
        )}
        <Paused perp={perp} />
        <FundingLog revision={p.revision} />
        {rules && <PerpEstimates rules={rules} />}
      </div>
    </Card>
  )
}

const names = new Intl.ListFormat('en-US')

/** Says that the account can't be liquidated for want of a price: why, since when, and what that does to the figures. */
function Paused({ perp: { liquidationPaused: paused, unpriced } }: { perp: PerpAccount }) {
  if (!paused) return null
  const halted = paused.symbols.filter((s) => !unpriced.includes(s))
  return (
    <div role="alert" className="space-y-1.5 rounded-lg bg-down/8 px-3 py-2.5 text-down">
      <p className="font-medium">Liquidation is paused{paused.since && ` since ${fmtDate(paused.since, { time: true })}`}</p>
      <p>Until every position has a live price, nothing in this account is liquidated, even where a real exchange would do it.</p>
      {unpriced.length > 0 && <p>There is no live price for {names.format(unpriced)}. The figures here count {unpriced.length > 1 ? 'them at their entry prices' : 'it at its entry price'}, so they may be wrong.</p>}
      {halted.length > 0 && (
        <p>
          {names.format(halted)} {halted.length > 1 ? 'are halted, so their prices are' : 'is halted, so its price is'} old. You can still close {halted.length > 1 ? 'them at the last prices' : 'it at the last price'}.
        </p>
      )}
    </div>
  )
}

const LOG_ROWS = 24

/** The latest hourly payments, read when opened. */
function FundingLog({ revision }: { revision?: number }) {
  const [open, setOpen] = useState(false)
  const [entries, setEntries] = useState<PerpCashEntry[] | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    if (!open) return
    const ctrl = new AbortController()
    api.perpFunding(LOG_ROWS, ctrl.signal).then(
      (r) => {
        setEntries(r.entries)
        setError('')
      },
      (err) => {
        if (!ctrl.signal.aborted) setError(errorMessage(err, 'Could not load the payments.'))
      },
    )
    return () => ctrl.abort()
  }, [open, revision])
  return (
    <details onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary className="cursor-pointer text-accent-ink hover:underline pointer-coarse:py-3">Latest funding payments</summary>
      {error ? (
        <p role="alert" className="mt-2">
          {error}
        </p>
      ) : !entries ? (
        <p className="mt-2">Loading…</p>
      ) : !entries.length ? (
        <p className="mt-2">None yet. Funding is charged on the hour.</p>
      ) : (
        <ul aria-label="Funding payments" className="mt-2 divide-y divide-border">
          {entries.map((e) => (
            <li key={`${e.at}-${e.kind}-${e.symbol}`} className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-0.5 py-1.5">
              <span>
                {fmtDate(e.at, { time: true })} ·{' '}
                {e.kind === 'insurance' ? (
                  'Loss beyond the account written off'
                ) : (
                  <>
                    <span className="font-mono text-text">{e.symbol}</span> {fmtQty(Math.abs(e.qty))} {e.qty > 0 ? 'long' : 'short'} at {fmtPrice(e.price)},{' '}
                    {fmtPct(e.rate * 100, { sign: true, decimals: 4 })}/h
                  </>
                )}
              </span>
              <PriceChange value={e.amount} kind="usd" className="text-[13px]" />
            </li>
          ))}
        </ul>
      )}
    </details>
  )
}

const MODES: { value: AccountMode; title: string; text: string }[] = [
  { value: 'standard', title: 'Standard', text: 'Positions up to 2× your equity, a 0.1% fee and no funding. Also trades listed stocks without a perpetual.' },
  {
    value: 'perp',
    title: 'Perp exchange rules',
    text: 'Modelled on PopDEX: its leverage caps (up to 20× on most of its stocks, less as a position grows), a 0.032% fee, hourly funding, and liquidation when margin runs out. At 20×, a 5% move against a full-size position takes its whole margin.',
  },
]

/** The reset dialog's choice of rules. */
export function ModeChoice({ value, onChange, disabled }: { value: AccountMode; onChange: (m: AccountMode) => void; disabled?: boolean }) {
  return (
    <fieldset disabled={disabled} className="mt-5 space-y-2">
      <legend className="label mb-2">Rules for the new account</legend>
      {MODES.map((m) => (
        <label
          key={m.value}
          className={cx(
            'flex cursor-pointer items-start gap-3 rounded-lg border p-3 transition-colors',
            value === m.value ? 'border-accent bg-accent-soft/40' : 'border-border hover:bg-surface-2',
          )}
        >
          <input type="radio" name="account-mode" value={m.value} checked={value === m.value} onChange={() => onChange(m.value)} className="mt-1 accent-accent" />
          <span className="min-w-0">
            <span className="block text-sm font-medium">{m.title}</span>
            <span className="mt-0.5 block text-[12.5px] leading-relaxed text-muted">{m.text}</span>
          </span>
        </label>
      ))}
    </fieldset>
  )
}
