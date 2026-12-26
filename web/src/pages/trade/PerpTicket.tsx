// The order ticket's parts for an account on perp exchange rules (contract "Perp accounts").
import { useCallback, useId, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { cx } from '../../lib/cx'
import { stoppedText, termsOf } from '../../lib/exchanges'
import { fmtDate, fmtPct, fmtPrice, fmtUsd } from '../../lib/format'
import { accountDerivatives, feeText, fundingPerDay, type PerpPreview } from '../../lib/perp'
import type { PerpRules, PerpTerms, Portfolio } from '../../lib/types'
import { usePoll } from '../../lib/usePoll'

/** Perp rules: a new position's leverage until the user picks one, the lowest cap of any symbol. */
export const DEFAULT_PERP_LEVERAGE = 5

/** The size's margin setting: 1× to the symbol's cap. */
export function LeverageSlider({ value, terms, onChange }: { value: number; terms: PerpTerms; onChange: (v: number) => void }) {
  const id = useId()
  const of = termsOf(terms)
  const stopped = stoppedText(terms)
  return (
    <div>
      <div className="flex items-baseline justify-between gap-3">
        <label htmlFor={id} className="label">
          Leverage
        </label>
        <output htmlFor={id} className="font-mono text-[15px] font-medium tabular-nums">
          {value}×
        </output>
      </div>
      <input
        id={id}
        type="range"
        min={1}
        max={terms.maxLeverage}
        step={1}
        value={value}
        aria-valuetext={`${value}×`}
        aria-describedby={`${id}-hint`}
        onChange={(e) => onChange(Number(e.target.value))}
        className="mt-1.5 block h-6 w-full cursor-pointer accent-accent pointer-coarse:h-11"
      />
      <div id={`${id}-hint`} className="flex justify-between gap-3 text-[11.5px] text-muted">
        <span>1×</span>
        <span className="text-right">
          up to {terms.maxLeverage}×{!terms.contract ? ' (our estimate, not on PopDEX)' : terms.estimated && ' (our estimate)'}
          {of && ` · ${of}`}
        </span>
      </div>
      {stopped && <p role="note" className="mt-1.5 text-[12px] leading-snug text-down">{stopped}</p>}
    </div>
  )
}

/** The current hourly funding rate in percent of what the account pays it on, polled; null until known. */
function useFundingPct(symbol: string) {
  const [at, setAt] = useState<{ symbol: string; pct: number | null } | null>(null)
  const load = useCallback(() => {
    accountDerivatives(symbol).then(
      (d) => setAt({ symbol, pct: d?.fundingRatePct ?? null }),
      () => {}, // the last rate stays; the next poll retries
    )
  }, [symbol])
  usePoll(load, 60_000, true, symbol)
  return at?.symbol === symbol ? at.pct : null
}

/** What the order does to the account, updated as it is typed. */
export function PerpSummary({
  symbol,
  price,
  portfolio,
  preview,
  row: Row,
}: {
  symbol: string
  price: number
  portfolio: Portfolio
  preview: PerpPreview | null
  row: (p: { label: string; children: ReactNode }) => ReactNode
}) {
  const rate = useFundingPct(symbol)
  const perDay = preview && rate != null ? fundingPerDay(preview.qty, price, rate) : null
  const liq = preview?.liquidationPrice
  return (
    <>
      <Row label="Margin needed">{!preview ? '—' : preview.margin > 0.005 ? fmtUsd(preview.margin) : `None, frees ${fmtUsd(-preview.margin)}`}</Row>
      <Row label={`Est. fee (${feeText(portfolio, preview?.feeRate)})`}>{preview ? fmtUsd(preview.fee) : '—'}</Row>
      <Row label="Est. funding per day">
        {perDay == null ? '—' : Math.abs(perDay) < 0.005 ? fmtUsd(0) : `You ${perDay < 0 ? 'pay' : 'receive'} ${fmtUsd(Math.abs(perDay))}`}
      </Row>
      <Row label="Margin ratio after">{!preview ? '—' : preview.ratioPct == null ? 'Nothing open' : fmtPct(preview.ratioPct, { decimals: 1 })}</Row>
      <Row label="Account liquidated at">
        {!preview ? (
          '—'
        ) : liq == null ? (
          preview.qty ? `No ${symbol} price alone` : 'Nothing open'
        ) : (
          <span className={cx(Math.abs(liq / price - 1) < 0.05 && 'text-down')}>
            {symbol} {fmtPrice(liq)} ({fmtPct((liq / price - 1) * 100, { sign: true, decimals: 1 })})
          </span>
        )}
      </Row>
    </>
  )
}

/** What the figures above rest on, in plain words. */
export function PerpNotes({ rules, terms, leverage }: { rules: PerpRules; terms: PerpTerms; leverage: number }) {
  const move = 100 / leverage
  const upTo = (t: PerpTerms['tiers'][number]) => fmtUsd(t.upTo, { compact: true, decimals: 1 })
  const full = terms.tiers.findLast((t) => t.maxLeverage >= leverage) ?? terms.tiers[0] // where the picked leverage ends
  return (
    <div className="space-y-2 text-[11.5px] leading-snug text-muted">
      <p>
        At {leverage}×, a {fmtPct(move, { decimals: Number.isInteger(move) ? 0 : 1 })} move against you is the whole margin of a position up to{' '}
        {upTo(full)}, and a full-size account is liquidated before that. The liquidation price covers every position together and assumes your other prices don’t move.
      </p>
      <p>
        The leverage cap falls as a position grows:{' '}
        {terms.tiers.map((t, i) => `${i ? `${t.maxLeverage}×` : `${t.maxLeverage}× on the first`} ${i ? 'to ' : ''}${upTo(t)}`).join(', ')}.{' '}
        {terms.wholeTier && 'Past a limit the whole position takes the lower leverage. '}
        {terms.venue === 'Binance'
          ? terms.estimated
            ? `Binance’s limits for ${terms.contract} aren’t known here, so the lowest ones it uses stand in.`
            : `These are Binance’s terms for ${terms.contract}, as recorded on ${fmtDate(terms.asOf)}.`
          : terms.contract
            ? `These are PopDEX’s terms for ${terms.contract}${terms.asOf ? `, last seen there on ${fmtDate(terms.asOf)}` : ''}${terms.since && terms.since !== terms.asOf ? ` and the same since ${fmtDate(terms.since)} at least` : ''}.`
            : 'PopDEX has no contract for this one, so its most cautious terms stand in.'}{' '}
        <Link to="/calendar#exchanges" className="text-accent-ink hover:underline">
          What changed lately
        </Link>
      </p>
      <p>Margin is checked every 15 s here. A real venue checks all the time, so a fast move can end worse than the price shown.</p>
      <PerpEstimates rules={rules} />
    </div>
  )
}

export function PerpEstimates({ rules }: { rules: PerpRules }) {
  return (
    <details>
      <summary className="cursor-pointer text-accent-ink hover:underline pointer-coarse:py-3">Which figures are estimates</summary>
      <ul className="mt-1.5 list-disc space-y-1 pl-4">
        {rules.estimates.map((e) => (
          <li key={e}>{e}</li>
        ))}
      </ul>
    </details>
  )
}

/** In place of the order button for an instrument the account's rules leave out. */
export function NoPerp({ symbol }: { symbol: string }) {
  return (
    <p role="note" className="rounded-lg bg-surface-2 px-3 py-2.5 text-[12.5px] leading-relaxed text-muted">
      {symbol} has no perpetual here, so your account can’t trade it on perp exchange rules. To trade it, reset to standard rules on the{' '}
      <Link to="/account" className="text-accent-ink hover:underline">
        Account page
      </Link>
      .
    </p>
  )
}
