import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { Button } from '../../components/ui/Button'
import { Card } from '../../components/ui/Card'
import { Chip, Choice, NumberField, Slider, SymbolField } from '../../components/ui/Fields'
import { IconAlert } from '../../components/ui/icons'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtPct } from '../../lib/format'
import { asked, GROUPS, MOVES, RISK_BLANK, riskWhatIf, writeRisk, type RiskBook, type RiskCompared, type RiskGroup, type RiskPast, type RiskQuery, type RiskTrial } from '../../lib/risk'
import { Ending } from './PastDays'
import { bets, collateral, liquidated, room, share, usd } from './words'

const STILL = { chips: 0, stocks: 0, coins: 0, other: 0 }
const PRESETS: { label: string; moves: Partial<Record<RiskGroup, number>> }[] = [
  { label: 'Chips −10%', moves: { chips: -10 } },
  { label: 'Everything −5%, coins −10%', moves: { chips: -5, stocks: -5, coins: -10, other: -5 } },
]
const move = (v: number) => (v === 0 ? 'no move' : fmtPct(v, { sign: true, decimals: 0 }))

/** Moves and one more trade, put on the positions before anything is opened. Nothing here is an order. */
export function WhatIf({ book, q, set }: { book: RiskBook; q: RiskQuery; set: (patch: Partial<RiskQuery>) => void }) {
  const [trial, setTrial] = useState<{ key: string; trial: RiskTrial } | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [attempt, setAttempt] = useState(0)
  const ask = { ...q, book: book.id }
  const key = writeRisk(ask)
  const on = asked(q)

  useEffect(() => {
    setError(null)
    if (!on) return
    const ctrl = new AbortController()
    const timer = setTimeout(() => {
      riskWhatIf(ask, ctrl.signal).then(
        (t) => setTrial({ key, trial: t }),
        (err) => {
          if (!ctrl.signal.aborted) setError(errorMessage(err, 'This could not be worked out. Please try again.'))
        },
      )
    }, 350) // a slider sends its last stop only
    return () => {
      clearTimeout(timer)
      ctrl.abort()
    }
  }, [key, attempt])

  // The groups held, and those a link or a preset has set. An empty account has none to move.
  const held = GROUPS.filter((g) => q[g.key] !== 0 || book.positions.some((p) => p.group === g.key))
  const shown = on && trial && trial.trial.book === book.id ? trial.trial : null
  return (
    <Card className="p-5" role="region" aria-label="What if">
      <h2 className="font-display text-[19px] leading-snug font-medium text-text">What if</h2>
      {held.length > 0 && (
        <>
          <div className="mt-3 flex flex-wrap gap-2">
            {PRESETS.map((p) => (
              <Chip key={p.label} onClick={() => set({ ...STILL, ...p.moves })}>
                {p.label}
              </Chip>
            ))}
            {held.some((g) => q[g.key] !== 0) && <Chip onClick={() => set(STILL)}>No move</Chip>}
          </div>
          <div className="mt-4 grid gap-x-6 gap-y-2 sm:grid-cols-2 lg:grid-cols-1">
            {held.map((g) => (
              <Slider key={g.key} label={g.label} value={q[g.key]} {...MOVES} text={move(q[g.key])} onChange={(v) => set({ [g.key]: v })} />
            ))}
          </div>
        </>
      )}

      <div className={cx('mt-4', held.length > 0 && 'border-t border-border pt-4')}>
        <h3 className="label mb-2">What if I also opened</h3>
        <div className="flex gap-2">
          <SymbolField label="Market of the trade" placeholder="Ticker, such as NVDA" value={q.symbol} onChange={(symbol) => symbol !== q.symbol && set({ symbol })} />
          {q.symbol && (
            <Button variant="ghost" className="h-12" onClick={() => set({ symbol: '', side: RISK_BLANK.side, size: RISK_BLANK.size, leverage: RISK_BLANK.leverage })}>
              Clear
            </Button>
          )}
        </div>
        {q.symbol && (
          <div className="mt-3 space-y-3">
            <Choice
              label="Side"
              className="w-full"
              value={q.side}
              onChange={(side) => set({ side })}
              items={[
                { value: 'long', label: 'Long' },
                { value: 'short', label: 'Short' },
              ]}
            />
            <NumberField label="Position size" value={q.size} min={1} max={100_000_000} prefix="$" onChange={(size) => size != null && set({ size })} />
            {book.liquidates && <Slider label="Leverage setting" value={Math.min(q.leverage, 100)} min={1} max={100} text={`${q.leverage}×`} onChange={(leverage) => set({ leverage })} />}
          </div>
        )}
      </div>

      {on && (
        <div className="mt-4 border-t border-border pt-4" aria-live="polite" aria-busy={!error && trial?.key !== key}>
          {error ? (
            <div role="alert" className="flex flex-wrap items-center gap-3 text-[13.5px] text-down">
              <IconAlert size={16} className="shrink-0" />
              <span className="min-w-0 flex-1">{error}</span>
              <Button variant="secondary" className="h-11" onClick={() => setAttempt((n) => n + 1)}>
                Try again
              </Button>
            </div>
          ) : shown ? (
            <div className={cx('transition-opacity', trial?.key !== key && 'opacity-60')}>
              <Result trial={shown} liquidates={book.liquidates} />
            </div>
          ) : (
            <p className="text-[13.5px] text-muted">Playing the past days…</p>
          )}
        </div>
      )}
    </Card>
  )
}

function Result({ trial: { before, after, account }, liquidates }: { trial: RiskTrial; liquidates: boolean }) {
  const last = after ?? before
  const trade = after?.trade
  return (
    <>
      {last.shock && (
        <div>
          <p className="text-[15px] leading-relaxed text-text">
            {after ? 'With the trade, this move' : 'This move'} comes to <strong className="font-mono font-semibold tabular-nums">{loss(last.shock)}</strong>.
          </p>
          <Ending past={last.shock} className="mt-1" />
          {after && before.shock && (
            <p className="mt-1 text-[13px] text-muted">
              Without it: {loss(before.shock)}
              {before.shock.fate === 'liquidated' ? ', liquidated' : ''}.
            </p>
          )}
        </div>
      )}
      {after && trade && (
        <div className={cx(last.shock && 'mt-4')}>
          <Compare before={before} after={after} liquidates={liquidates} />
          <ul className="mt-3 space-y-1.5 text-[13px] leading-snug text-muted">
            {trade.fits === false && (
              <li className="flex items-start gap-1.5 text-down">
                <IconAlert size={14} className="mt-0.5 shrink-0" />
                The free margin does not carry this trade{liquidates && ` at ${trade.leverage}×`}.
              </li>
            )}
            {trade.fits == null && <li>Whether the free margin carries this trade is not known.</li>}
            <li>
              {liquidates ? `At ${trade.leverage}×, after` : 'After'} {usd(trade.fee)} in fees. {account === 'paper' ? 'Nothing is opened from here.' : 'This page can’t place it: your real account is only read.'}
            </li>
          </ul>
          {account === 'paper' && (
            <Link to={`/trade/${encodeURIComponent(trade.symbol)}`} className="mt-1 inline-flex min-h-11 items-center text-[13px] font-medium text-accent-ink hover:underline">
              Go to {trade.symbol} on paper
            </Link>
          )}
        </div>
      )}
      {last.leftOut.length > 0 && <p className="mt-2 text-[13px] leading-snug text-muted">Not in the past days: {last.leftOut.join(', ')}. There is no price, or too little history to play.</p>}
    </>
  )
}

const loss = (p: RiskPast) => `${usd(p.pnl)}${p.equityPct != null ? ` (${share(p.equityPct)} of the account)` : ''}`
const worst = (s: RiskCompared) => (s.past.worstDays[0] ? usd(s.past.worstDays[0].pnl) : s.past.days ? 'No loss' : 'Unknown')

function Compare({ before, after, liquidates }: { before: RiskCompared; after: RiskCompared; liquidates: boolean }) {
  const rows: [string, (s: RiskCompared) => string][] = [
    ['Worst past day', worst],
    ...(liquidates
      ? ([
          ['Move that liquidates it', room],
          ['Past days liquidated', liquidated],
          ['Collateral to outlast them all', collateral],
        ] as [string, (s: RiskCompared) => string][])
      : []),
    ['Separate bets', bets],
  ]
  return (
    <table className="w-full text-[13px]">
      <thead>
        <tr className="border-b border-border text-[12px] text-muted">
          <th scope="col" className="sr-only">
            Figure
          </th>
          <th scope="col" className="w-[30%] py-1.5 text-right font-medium">
            Now
          </th>
          <th scope="col" className="w-[30%] py-1.5 pl-3 text-right font-medium">
            With it
          </th>
        </tr>
      </thead>
      <tbody className="divide-y divide-border">
        {rows.map(([label, of]) => (
          <tr key={label}>
            <th scope="row" className="py-2 pr-2 text-left font-normal text-text">
              {label}
            </th>
            <td className="py-2 text-right font-mono text-[12.5px] text-muted tabular-nums">{before.gross > 0 ? of(before) : '—'}</td>
            <td className="py-2 pl-3 text-right font-mono text-[12.5px] font-medium text-text tabular-nums">{of(after)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}
