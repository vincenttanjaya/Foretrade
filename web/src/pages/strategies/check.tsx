import { useState, type ReactNode } from 'react'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { Card, CardHeader } from '../../components/ui/Card'
import { Skeleton } from '../../components/ui/Spinner'
import { checkRun, luckLine, type CheckPart, type CheckSetting, type StrategyCheck } from '../../lib/check'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtDate, fmtPct } from '../../lib/format'
import type { PerpOptions } from '../../lib/perpBacktest'
import type { StrategySpec } from '../../lib/types'
import { useLoad } from './parts'
import { fmtDD, isoAt } from './strategy'

const signed = (x: number, decimals = 1) => fmtPct(x, { sign: true, decimals })
const plain = (x: number) => String(Number(x.toFixed(2)))
const tone = (x: number) => (x < 0 ? 'text-down' : x > 0 ? 'text-up' : 'text-text')

type Asked = { spec: StrategySpec; endT: number | undefined; perp?: PerpOptions | null }

/** Whether the backtest above is more than luck: asked again for every run that is shown. */
export function CheckCard(asked: Asked) {
  return (
    <Card className="mt-6">
      <CardHeader label="Checks" title="Could this be luck?" />
      <Check key={JSON.stringify(asked)} {...asked} />
    </Card>
  )
}

/** The same for a run with leverage, asked for once it is opened. */
export function CheckDetails(asked: Asked) {
  const [open, setOpen] = useState(false)
  return (
    <details onToggle={(e) => e.currentTarget.open && setOpen(true)}>
      <summary className="tap mx-5 inline-flex min-h-11 cursor-pointer items-center text-[13.5px] font-medium text-text">Could this be luck?</summary>
      {open && <Check key={JSON.stringify(asked)} {...asked} />}
    </details>
  )
}

function Check({ spec, endT, perp = null }: Asked) {
  const { data, error, retry } = useLoad((signal) => checkRun(spec, endT, perp, signal))
  if (data) return <Found c={data} />
  if (error)
    return (
      <div className="px-5 pb-5">
        <p role="alert" className="text-[13.5px] text-down">
          {errorMessage(error, 'The check did not finish. Please try again.')}
        </p>
        <Button variant="secondary" className="mt-3 h-11" onClick={retry}>
          Try again
        </Button>
      </div>
    )
  return (
    <div role="status" aria-label="Checking the backtest" className="px-5 pb-5">
      <Skeleton className="h-7 w-72 max-w-full" />
      <p className="mt-2 text-[13px] text-muted">Taking the same trades at 1,000 sets of random dates…</p>
    </div>
  )
}

function Found({ c }: { c: StrategyCheck }) {
  const { luck, parts, best, nearby, costs } = c
  return (
    <div>
      <div className="px-5 pb-5">
        <p className="max-w-3xl font-display text-[21px] leading-snug font-medium text-pretty text-text md:text-[24px]">{c.headline}</p>
      </div>
      {luck && (
        <Finding title="Random dates" flag={luck.flag} read={luck.read}>
          <LuckLine luck={luck} result={c.totalReturnPct} />
        </Finding>
      )}
      {parts && (
        <Finding title="Earlier and later" flag={parts.flag} read={parts.read}>
          <Parts earlier={parts.earlier} later={parts.later} />
        </Finding>
      )}
      {best && <Finding title={`Without the best ${best.count}`} flag={best.flag} read={best.read} />}
      {nearby && (
        <Finding title="Nearby settings" flag={nearby.flag} read={nearby.read}>
          <Nearby nearby={nearby} />
        </Finding>
      )}
      {costs && <Finding title="Costs doubled" flag={costs.flag} read={costs.read} />}
      {c.notes.length > 0 && (
        <details className="border-t border-border px-5 py-1">
          <summary className="tap inline-flex min-h-11 cursor-pointer items-center text-[13.5px] font-medium text-text">How this was checked</summary>
          <ul className="mt-1 mb-3 max-w-3xl list-disc space-y-1.5 pl-5 text-[13px] leading-relaxed text-muted">
            {c.notes.map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
        </details>
      )}
    </div>
  )
}

function Finding({ title, flag, read, children }: { title: string; flag: boolean; read: string; children?: ReactNode }) {
  return (
    <section className="grid gap-x-6 gap-y-1.5 border-t border-border px-5 py-4 md:grid-cols-[11rem_minmax(0,1fr)]">
      <h3 className="flex items-center gap-2 self-start text-[13.5px] font-medium text-text md:pt-0.5">
        {title}
        {flag && <Badge tone="accent">Careful</Badge>}
      </h3>
      <div className="min-w-0">
        <p className="max-w-3xl text-[14.5px] leading-relaxed text-pretty text-text">{read}</p>
        {children}
      </div>
    </section>
  )
}

/** The result on the range that random dates gave. */
function LuckLine({ luck, result }: { luck: NonNullable<StrategyCheck['luck']>; result: number }) {
  const at = luckLine(luck.lowPct, luck.highPct, luck.medianPct, result)
  return (
    <div className="mt-3 max-w-xl">
      <div aria-hidden className="relative h-6">
        <div className="absolute inset-x-0 top-1/2 h-px bg-border" />
        <div className="absolute top-1/2 h-2.5 -translate-y-1/2 rounded-full bg-muted/30" style={{ left: `${at.low}%`, width: `${Math.max(at.high - at.low, 1)}%` }} />
        <div className="absolute top-1/2 h-4 w-0.5 -translate-x-1/2 -translate-y-1/2 bg-muted" style={{ left: `${at.median}%` }} />
        <div className="absolute top-1/2 size-3.5 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-surface bg-accent" style={{ left: `${at.result}%` }} />
      </div>
      <dl className="mt-1.5 flex flex-wrap gap-x-5 gap-y-1 text-[12.5px] text-muted">
        <div className="flex items-center gap-1.5">
          <span aria-hidden className="size-2.5 rounded-full bg-accent" />
          <dt>These rules</dt>
          <dd className="font-mono text-text">{signed(result)}</dd>
        </div>
        <div className="flex items-center gap-1.5">
          <span aria-hidden className="h-3 w-0.5 bg-muted" />
          <dt>Random dates, the middle</dt>
          <dd className="font-mono text-text">{signed(luck.medianPct)}</dd>
        </div>
        <div className="flex items-center gap-1.5">
          <span aria-hidden className="h-2 w-4 rounded-full bg-muted/30" />
          <dt>nine in ten</dt>
          <dd className="font-mono text-text">
            {signed(luck.lowPct)} to {signed(luck.highPct)}
          </dd>
        </div>
      </dl>
    </div>
  )
}

const th = 'label px-2 py-2 text-right font-medium align-bottom first:pl-0 first:text-left last:pr-0'
const td = 'px-2 py-2 text-right font-mono tabular-nums first:pl-0 first:text-left first:font-sans last:pr-0'

function Parts({ earlier, later }: { earlier: CheckPart; later: CheckPart }) {
  const day = (t: number) => fmtDate(isoAt(t))
  const lines: { label: string; value: (p: CheckPart) => string; color?: (p: CheckPart) => string }[] = [
    { label: 'These rules', value: (p) => signed(p.totalReturnPct), color: (p) => tone(p.totalReturnPct) },
    { label: 'Just holding', value: (p) => signed(p.buyHoldReturnPct) },
    { label: 'Average trade', value: (p) => (p.perTradePct == null ? 'none' : signed(p.perTradePct, 2)) },
    { label: 'Trades', value: (p) => String(p.trades) },
    { label: 'Worst fall', value: (p) => fmtDD(p.maxDrawdownPct) },
  ]
  return (
    <table className="mt-3 w-full max-w-xl text-[13px]">
      <caption className="sr-only">The rules in the earlier and the later part of the history</caption>
      <thead>
        <tr>
          <td />
          {[earlier, later].map((p, i) => (
            <th key={i} scope="col" className={cx(th, 'normal-case')}>
              {i ? 'Later' : 'Earlier'}
              <span className="block font-sans text-[11.5px] whitespace-nowrap font-normal tracking-normal text-muted">from {day(p.startT)}</span>
            </th>
          ))}
        </tr>
      </thead>
      <tbody className="divide-y divide-border border-t border-border">
        {lines.map((l) => (
          <tr key={l.label}>
            <th scope="row" className={cx(td, 'font-normal text-muted')}>
              {l.label}
            </th>
            {[earlier, later].map((p, i) => (
              <td key={i} className={cx(td, l.color?.(p) ?? 'text-text')}>
                {l.value(p)}
              </td>
            ))}
          </tr>
        ))}
      </tbody>
    </table>
  )
}

function Nearby({ nearby: { rows, cols, cells } }: { nearby: NonNullable<StrategyCheck['nearby']> }) {
  const now = (s: CheckSetting | null, i: number) => !s || s.values[i] === s.now
  const head = (on: boolean) => cx('px-1 py-1.5 text-center font-mono text-[12px] tabular-nums', on ? 'font-medium text-text' : 'font-normal text-muted')
  return (
    <div className="mt-3 max-w-xl">
      <p className="mb-1 text-[12.5px] text-muted">
        Across: <span className="text-text">{cols.label}</span>
        {rows && (
          <>
            . Down: <span className="text-text">{rows.label}</span>
          </>
        )}
        . These rules are the outlined one.
      </p>
      <table className="w-full table-fixed border-separate border-spacing-1 text-[12.5px]">
        <caption className="sr-only">The return with nearby settings</caption>
        <thead>
          <tr>
            {rows && <td className="w-10" />}
            {cols.values.map((v, i) => (
              <th key={v} scope="col" className={head(now(cols, i))}>
                {plain(v)}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {cells.map((line, r) => (
            <tr key={r}>
              {rows && (
                <th scope="row" className={head(now(rows, r))}>
                  {plain(rows.values[r])}
                </th>
              )}
              {line.map((cell, i) => {
                const x = cell.returnPct
                return (
                  <td
                    key={i}
                    title={x == null ? 'These settings cannot be run' : `${cell.trades} trades`}
                    className={cx(
                      'h-9 rounded-md text-center font-mono tabular-nums',
                      x == null ? 'bg-surface-2 text-muted' : x > 0 ? 'bg-up/10 text-up' : x < 0 ? 'bg-down/10 text-down' : 'bg-surface-2 text-text',
                      now(cols, i) && now(rows, r) && 'outline-2 outline-accent',
                    )}
                  >
                    {x == null ? 'n/a' : signed(x, 0)}
                  </td>
                )
              })}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
