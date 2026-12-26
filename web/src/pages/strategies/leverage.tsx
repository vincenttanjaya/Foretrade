import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { Button } from '../../components/ui/Button'
import { Card, CardHeader } from '../../components/ui/Card'
import { Input, Label, Select } from '../../components/ui/Input'
import { LineChart } from '../../components/ui/LineChart'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtPct, fmtUsd } from '../../lib/format'
import { BLANK_FORM, perpBacktest, readForm, type LeverageLevel, type PerpBacktest, type PerpField, type PerpForm, type PerpOptions } from '../../lib/perpBacktest'
import type { StrategySpec } from '../../lib/types'
import { CheckDetails } from './check'
import { QUOTE_FEED_LISTINGS } from './quoteFeeds'
import { fmtDD, fmtIndex, tuneText } from './strategy'
import { TradesTable } from './trades'

const LEVERAGE = [1, 3, 5, 10, 20]
const signed = (x: number) => fmtPct(x, { sign: true, decimals: 1 })

type Result = { spec: StrategySpec; options: PerpOptions; res: PerpBacktest }

/**
 * The same rules on a perp exchange: borrowed money, funding every hour, and liquidation when the margin runs out.
 * It never touches the plain backtest above it. `onRules` hears the rules a result was made with.
 */
export function LeverageCard({ spec, onRules }: { spec: StrategySpec; onRules: (options: PerpOptions | null) => void }) {
  const [leverage, setLeverage] = useState(10)
  const [form, setForm] = useState<PerpForm>(BLANK_FORM)
  const [result, setResult] = useState<Result | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const ask = useRef(0) // the newest request: an older answer is dropped
  const { options, errors } = readForm(leverage, form)
  const rules = JSON.stringify(spec)

  async function run(options: PerpOptions) {
    const mine = ++ask.current
    setBusy(true)
    setError(null)
    try {
      const res = await perpBacktest(spec, options)
      if (mine !== ask.current) return
      setResult({ spec, options, res })
      onRules(options)
    } catch (err) {
      if (mine === ask.current) setError(errorMessage(err, 'The backtest failed. Please try again.'))
    } finally {
      if (mine === ask.current) setBusy(false)
    }
  }

  // A re-tune above changes the rules, so an answer already on screen is asked again for the new ones.
  useEffect(() => {
    if (result && JSON.stringify(result.spec) !== rules) void run(result.options)
  }, [rules])

  function submit(e: FormEvent) {
    e.preventDefault()
    if (options && !busy) void run(options)
  }

  if (spec.symbol in QUOTE_FEED_LISTINGS) return null // no perpetual to borrow against
  const stale = result != null && (busy || JSON.stringify(result.options) !== JSON.stringify(options))

  return (
    <Card className="mt-6">
      <CardHeader label="On a perp exchange" title="The same rules with leverage" />
      <form onSubmit={submit} className="px-5 pb-5">
        <p className="-mt-1 mb-4 max-w-2xl text-[13.5px] leading-relaxed text-muted">
          Borrowed money makes every move bigger, costs funding each hour, and ends a trade early when the margin runs out. Free and not saved.
        </p>
        <div className="flex flex-wrap items-center gap-3">
          <div role="group" aria-label="Leverage" className="inline-flex max-sm:w-full rounded-lg border border-border bg-surface-2 p-0.5">
            {LEVERAGE.map((l) => (
              <button
                key={l}
                type="button"
                aria-pressed={l === leverage}
                onClick={() => setLeverage(l)}
                className={cx(
                  'h-11 min-w-11 flex-1 rounded-md px-3 font-mono text-[14px] font-medium tabular-nums transition-colors',
                  l === leverage ? 'bg-surface text-text shadow-[0_1px_2px_rgb(0_0_0/0.08)]' : 'text-muted hover:text-text',
                )}
              >
                {l}×
              </button>
            ))}
          </div>
          <Button type="submit" variant="primary" loading={busy} disabled={!options} className="h-11 max-sm:w-full">
            {busy ? 'Testing…' : `Test at ${leverage}×`}
          </Button>
        </div>
        <Costs spec={spec} form={form} errors={errors} onChange={setForm} />
        {error && (
          <p role="alert" className="mt-3 text-[13px] text-down">
            {error}
          </p>
        )}
      </form>
      {result && <Answer result={result} stale={stale} />}
    </Card>
  )
}

function Costs({ spec, form, errors, onChange }: { spec: StrategySpec; form: PerpForm; errors: Partial<Record<PerpField, string>>; onChange: (f: PerpForm) => void }) {
  const id = useId()
  const [open, setOpen] = useState(false)
  const field = (key: PerpField, label: string, placeholder: string, hint: string) => (
    <div className="min-w-0">
      <Label htmlFor={`${id}-${key}`}>{label}</Label>
      <Input
        id={`${id}-${key}`}
        inputMode="decimal"
        value={form[key]}
        placeholder={placeholder}
        aria-invalid={!!errors[key] || undefined}
        aria-describedby={`${id}-${key}-hint`}
        onChange={(e) => onChange({ ...form, [key]: e.target.value })}
        className="font-mono tabular-nums"
      />
      <p id={`${id}-${key}-hint`} className={cx('mt-1 text-[12px] leading-snug', errors[key] ? 'text-down' : 'text-muted')}>
        {errors[key] ?? hint}
      </p>
    </div>
  )
  return (
    // An error inside must not hide behind a closed summary.
    <details className="mt-3" open={open || Object.keys(errors).length > 0} onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary className="tap inline-flex min-h-11 cursor-pointer items-center text-[13.5px] font-medium text-text">Margin, fees and funding</summary>
      <div className="mt-1 grid gap-x-4 gap-y-4 sm:grid-cols-2 lg:grid-cols-3">
        {field('margin', 'Margin per trade %', tuneText(spec.positionPct), 'Of the account, posted for each trade.')}
        <div className="min-w-0">
          <Label htmlFor={`${id}-mode`}>Margin mode</Label>
          <Select id={`${id}-mode`} aria-describedby={`${id}-mode-hint`} value={form.mode} onChange={(e) => onChange({ ...form, mode: e.target.value as PerpForm['mode'] })}>
            <option value="isolated">Isolated</option>
            <option value="cross">Cross</option>
          </Select>
          <p id={`${id}-mode-hint`} className="mt-1 text-[12px] leading-snug text-muted">
            {form.mode === 'isolated' ? 'A trade can lose the margin it posted, no more.' : 'The whole account stands behind each trade.'}
          </p>
        </div>
        {field('account', 'Account $', '10,000', 'A bigger one gets less leverage.')}
        {field('fee', 'Fee per side %', '0.032', 'PopDEX takes 0.032%. Many exchanges take about 0.05%.')}
        {field('slippage', 'Slippage, basis points', '2', 'Lost on every fill. 100 is 1%.')}
        {field('funding', 'Funding per 8 hours %', 'as settled', 'Only for the hours no exchange’s rate is known.')}
      </div>
    </details>
  )
}

function Answer({ result, stale }: { result: Result; stale: boolean }) {
  const { res, spec } = result
  const p = res.perp
  const [headline, ...rest] = p.read
  const facts = [
    { label: 'Account at the end', value: fmtUsd(p.endUsd, { decimals: 0 }), sub: `from ${fmtUsd(p.accountUsd, { decimals: 0 })}` },
    { label: 'Worst fall', value: fmtDD(p.worstDrawdownPct), sub: 'the lows inside bars too' },
    { label: p.fundingPct > 0 ? 'Funding received' : 'Funding paid', value: fmtPct(Math.abs(p.fundingPct), { decimals: 1 }), sub: 'of the starting account' },
    { label: 'Fees paid', value: fmtPct(p.feesPct, { decimals: 1 }), sub: 'of the starting account' },
  ]
  return (
    <div aria-busy={stale} className={cx('border-t border-border transition-opacity', stale && 'opacity-60')}>
      <div aria-live="polite" className="px-5 pt-5">
        <p className="max-w-3xl font-display text-[21px] leading-snug font-medium text-pretty text-text md:text-[24px]">{headline}</p>
        {rest.map((line) => (
          <p key={line} className="mt-1.5 max-w-3xl text-[14.5px] leading-relaxed text-pretty text-text">
            {line}
          </p>
        ))}
      </div>

      <Levels levels={p.levels} current={p.leverage} max={p.maxLeverage} venue={p.venue} />

      <div className="px-5 pt-6">
        <div className="label mb-3">Growth of 100</div>
        <LineChart
          height={240}
          format={fmtIndex}
          series={[
            { name: `The rules at ${p.leverage}×`, points: res.equity ?? [] },
            { name: `Buy & hold ${spec.symbol}, no leverage`, points: res.benchmark ?? [] },
          ]}
        />
      </div>

      <dl className="mt-6 grid grid-cols-2 gap-px border-y border-border bg-border lg:grid-cols-4">
        {facts.map((f) => (
          <div key={f.label} className="min-w-0 bg-surface px-5 py-3.5">
            <dt className="text-[12.5px] text-muted">{f.label}</dt>
            <dd className="mt-0.5 font-mono text-[17px] font-medium text-text tabular-nums">{f.value}</dd>
            <dd className="text-[12px] text-muted">{f.sub}</dd>
          </div>
        ))}
      </dl>

      {(res.metrics?.trades ?? 0) > 0 && <CheckDetails spec={spec} endT={res.metrics?.endT} perp={result.options} />}
      <details className="px-5">
        <summary className="tap inline-flex min-h-11 cursor-pointer items-center text-[13.5px] font-medium text-text">What this rests on</summary>
        <ul className="mt-1 mb-2 max-w-3xl list-disc space-y-1.5 pl-5 text-[13px] leading-relaxed text-muted">
          {p.notes.map((n) => (
            <li key={n}>{n}</li>
          ))}
          <li>One stretch of history. It does not say what comes next.</li>
        </ul>
      </details>
      <details className="pb-2">
        <summary className="tap mx-5 inline-flex min-h-11 cursor-pointer items-center text-[13.5px] font-medium text-text">
          {res.trades.length === 100 ? 'The last 100 trades' : res.trades.length === 1 ? 'The trade' : `The ${res.trades.length} trades`} at {p.leverage}×
        </summary>
        <TradesTable trades={res.trades} daily={spec.interval === '1d'} account />
      </details>
    </div>
  )
}

/** The rules beside just holding, at every leverage: the numbers a trader picks one on. */
function Levels({ levels, current, max, venue }: { levels: LeverageLevel[]; current: number; max: number; venue: string }) {
  const th = 'label px-2 py-2.5 text-right font-medium align-bottom first:pl-5 first:text-left last:pr-5'
  const td = 'px-2 py-3 text-right font-mono tabular-nums first:pl-5 first:text-left last:pr-5'
  const tone = (x: number) => (x < 0 ? 'text-down' : x > 0 ? 'text-up' : 'text-text')
  return (
    <div className="mt-5 overflow-x-auto border-t border-border">
      <table className="w-full text-[13px]">
        <caption className="sr-only">These rules and buying and holding, at each leverage</caption>
        <thead className="bg-surface-2">
          <tr>
            <th scope="col" className={th}>
              At
            </th>
            <th scope="col" className={th}>
              Rules
            </th>
            <th scope="col" className={th}>
              Worst fall
            </th>
            <th scope="col" className={th}>
              Liquidated
            </th>
            <th scope="col" className={th}>
              Just holding
            </th>
          </tr>
        </thead>
        <tbody className="divide-y divide-border">
          {levels.map((l) => (
            <tr key={l.leverage} aria-current={l.leverage === current || undefined} className={cx(l.leverage === current && 'bg-accent-soft')}>
              <th scope="row" className={cx(td, 'font-medium text-text')}>
                {l.leverage}×
              </th>
              {l.allowed ? (
                <>
                  <td className={cx(td, tone(l.totalReturnPct))}>{signed(l.totalReturnPct)}</td>
                  <td className={cx(td, 'text-text')}>{fmtDD(l.worstDrawdownPct)}</td>
                  <td className={cx(td, l.liquidations ? 'text-down' : 'text-muted')}>
                    {l.liquidations ? `${l.liquidations} of ${l.trades}` : 'none'}
                  </td>
                  <td className={cx(td, tone(l.holdReturnPct))}>
                    {signed(l.holdReturnPct)}
                    {l.holdLiquidated && <span className="block font-sans text-[12px] text-muted">liquidated</span>}
                  </td>
                </>
              ) : (
                <td colSpan={4} className="px-2 py-3 pr-5 text-right text-[12.5px] text-muted">
                  {venue} allows at most {max}×
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
