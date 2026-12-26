// /account/rules: where the account stands today, the rules, a position sizer, and the rules the user went past.
import { useCallback, useEffect, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { PageHeader } from '../../components/layout/AppShell'
import { Badge } from '../../components/ui/Badge'
import { Button, buttonClass } from '../../components/ui/Button'
import { Card, CardHeader } from '../../components/ui/Card'
import { EmptyState } from '../../components/ui/EmptyState'
import { IconAlert, IconCheck } from '../../components/ui/icons'
import { Skeleton } from '../../components/ui/Spinner'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtDate, fmtPct, fmtUsd } from '../../lib/format'
import { plan, RULES, type LossPeriod, type Overrides, type PlanToday, type RuleSettings } from '../../lib/plan'
import { usePortfolio } from '../../lib/portfolio'
import { clock, usePlanToday } from './RiskBlock'
import { RealRulesCard } from './RealRules'
import { RulesForm } from './RulesForm'
import { Sizer } from './Sizer'

const usd = (x: number) => fmtUsd(x, { decimals: Math.abs(x) >= 100 ? 0 : 2 })

/** A read that can be tried again: null while loading, `error` when it failed. */
function useRead<T>(read: (signal: AbortSignal) => Promise<T>, fallback: string) {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState('')
  const [turn, setTurn] = useState(0)
  useEffect(() => {
    const ctl = new AbortController()
    setError('')
    read(ctl.signal).then(
      (d) => !ctl.signal.aborted && setData(d),
      (err) => !ctl.signal.aborted && setError(errorMessage(err, fallback)),
    )
    return () => ctl.abort()
  }, [read, fallback, turn])
  return { data, setData, error, retry: () => setTurn((n) => n + 1) }
}

export function RulesPage() {
  const settings = useRead<RuleSettings>(plan.rules, 'Your rules could not be loaded.')
  const today = usePlanToday()
  const [saves, setSaves] = useState(0)
  return (
    <div className="mx-auto max-w-4xl px-4 pt-5 pb-8 md:px-8 md:py-10">
      <PageHeader
        label="Paper and real"
        title="My rules"
        subtitle="Limits you set for yourself. They hold back paper orders that add risk, and are checked against your real accounts."
        actions={
          <Link to="/account" className={buttonClass('secondary')}>
            Back to account
          </Link>
        }
      />
      <TodayCard key={saves} today={today} />
      <RealRulesCard key={`real-${saves}`} />
      <div className="mt-6">
        {settings.data ? (
          <RulesForm
            settings={settings.data}
            onSaved={(s) => {
              settings.setData(s)
              setSaves((n) => n + 1)
            }}
          />
        ) : settings.error ? (
          <EmptyState
            icon={<IconAlert size={20} />}
            title="Your rules didn’t load"
            description={`${settings.error} They still count: the server holds every paper order to them.`}
            action={
              <Button variant="secondary" size="lg" onClick={settings.retry}>
                Try again
              </Button>
            }
          />
        ) : (
          <Skeleton className="h-96 w-full" />
        )}
      </div>
      <Sizer />
      <PastRules />
    </div>
  )
}

/** Reads the account itself after a save (the poll's last reading is from before it). */
function TodayCard({ today: polled }: { today: PlanToday | null }) {
  const [own, setOwn] = useState<PlanToday | null>(null)
  useEffect(() => {
    let gone = false
    plan.today().then((t) => !gone && setOwn(t), () => {})
    return () => {
      gone = true
    }
  }, [])
  useEffect(() => {
    if (polled) setOwn(polled)
  }, [polled])
  if (!own) return <Skeleton className="mt-6 h-32 w-full" />
  return (
    <Card className="mt-6 overflow-hidden">
      <CardHeader label="Paper account" title="Where you stand" actions={own.coolDownUntil ? <Badge tone="down">Cool-down until {clock(own.coolDownUntil)}</Badge> : undefined} />
      <dl className="grid grid-cols-2 gap-px border-t border-border bg-border md:grid-cols-4">
        <PeriodFact label="Today" period={own.day} />
        <PeriodFact label="This week" period={own.week} />
        <Fact label="Open risk" note={own.unstopped.length > 0 ? `No stop: ${own.unstopped.slice(0, 3).join(', ')}${own.unstopped.length > 3 ? '…' : ''}` : 'if every stop is hit'}>
          {own.openRiskPct == null ? '—' : fmtPct(own.openRiskPct, { decimals: 1 })}
        </Fact>
        <Fact label="Total leverage" note={`${own.positions} ${own.positions === 1 ? 'position' : 'positions'}`}>
          {own.leverage.toFixed(2)}×
        </Fact>
      </dl>
    </Card>
  )
}

function PeriodFact({ label, period }: { label: string; period: LossPeriod }) {
  const { pnl, pnlPct, limitUsd, hit, reachedAt } = period
  const note =
    hit ? `limit${limitUsd != null ? ` ${usd(limitUsd)}` : ''} reached${reachedAt ? ` at ${clock(reachedAt)}` : ''}` : pnl == null ? 'couldn’t be worked out' : limitUsd != null ? `limit ${usd(limitUsd)}` : pnlPct != null ? fmtPct(pnlPct, { sign: true, decimals: 1 }) : ''
  return (
    <Fact label={label} note={note} tone={hit ? 'text-down' : undefined}>
      {pnl == null ? '—' : fmtUsd(pnl, { sign: true, decimals: Math.abs(pnl) >= 100 ? 0 : 2 })}
    </Fact>
  )
}

function Fact({ label, note, tone, children }: { label: string; note?: string; tone?: string; children: ReactNode }) {
  return (
    <div className="min-w-0 bg-surface px-5 py-3.5">
      <dt className="label">{label}</dt>
      <dd>
        <span className={cx('mt-1 block font-mono text-[17px] tabular-nums', tone ?? 'text-text')}>{children}</span>
        {note && <span className={cx('block text-[12px] leading-snug', tone ?? 'text-muted')}>{note}</span>}
      </dd>
    </div>
  )
}

const DAYS = 90

/** The reminders paper trades went past, and how the worst trades relate to them. */
function PastRules() {
  const { portfolio } = usePortfolio()
  const revision = portfolio?.revision ?? 0
  // eslint-disable-next-line react-hooks/exhaustive-deps -- revision: a fill or a close changes the list
  const read = useCallback((signal: AbortSignal) => plan.overrides(DAYS, signal), [revision])
  const { data, error, retry } = useRead<Overrides>(read, 'This list could not be loaded.')
  const [all, setAll] = useState(false)
  const shown = data ? (all ? data.overrides : data.overrides.slice(0, 8)) : []
  return (
    <Card className="mt-6 overflow-hidden">
      <CardHeader label={`Last ${DAYS} days · paper`} title="Rules you went past" />
      {error ? (
        <div className="flex flex-wrap items-center justify-between gap-3 px-5 pb-5 text-[13px] text-muted">
          <span>{error}</span>
          <Button variant="secondary" size="lg" onClick={retry}>
            Try again
          </Button>
        </div>
      ) : !data ? (
        <Skeleton className="mx-5 mb-5 h-16" />
      ) : data.overrides.length === 0 ? (
        <p className="flex items-start gap-2 px-5 pb-5 text-[13px] leading-snug text-muted">
          <IconCheck size={16} className="mt-px shrink-0 text-up" /> None. When you tick a reminder and go on, it is kept here with how the trade ended.
        </p>
      ) : (
        <>
          <p className="px-5 pb-4 text-[14px] leading-snug text-text">
            {data.worst.trades === 0
              ? 'No losing trade has closed in this time.'
              : `${data.worst.broke} of your ${data.worst.trades === 1 ? 'only losing trade' : `${data.worst.trades} worst trades`} went past one of your rules.`}
          </p>
          <ul className="divide-y divide-border border-t border-border">
            {shown.map((o) => (
              <li key={`${o.tradeId}-${o.key}`} className="flex items-start justify-between gap-4 px-5 py-3">
                <div className="min-w-0">
                  <p className="text-[13.5px] font-medium text-text">
                    {o.side === 'buy' ? 'Buy' : 'Sell'} {o.symbol} · {RULES[o.key]?.name ?? o.key}
                  </p>
                  <p className="text-[12.5px] leading-snug text-muted">{o.text}</p>
                  <p className="text-[12px] text-muted">
                    {fmtDate(o.at, { time: true })}
                    {!o.ticked && ' · filled by an automation, so nobody was asked'}
                  </p>
                </div>
                <span className={cx('shrink-0 font-mono text-[13px] tabular-nums', o.pnl == null ? 'text-muted' : o.pnl < 0 ? 'text-down' : 'text-up')}>
                  {o.pnl == null ? 'open' : fmtUsd(o.pnl, { sign: true, decimals: Math.abs(o.pnl) >= 100 ? 0 : 2 })}
                </span>
              </li>
            ))}
          </ul>
          {data.overrides.length > shown.length && (
            <div className="border-t border-border p-3 text-center">
              <Button variant="ghost" size="lg" onClick={() => setAll(true)}>
                Show all {data.overrides.length}
              </Button>
            </div>
          )}
        </>
      )}
    </Card>
  )
}
