// The user's rules against their real accounts. Reading only: an order on an exchange never passes through Foretrade.
import { useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { RealBadge } from '../../pages/live/PositionCard'
import { Button, buttonClass } from '../../components/ui/Button'
import { Card, CardHeader } from '../../components/ui/Card'
import { IconAlert, IconCheck, IconChevron, IconInfo } from '../../components/ui/icons'
import { Skeleton } from '../../components/ui/Spinner'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtUsd, timeAgo } from '../../lib/format'
import { plan, RULES, type Finding, type RealResult, type RealRules, type RealRulesAccount } from '../../lib/plan'
import { usePoll } from '../../lib/usePoll'

const VENUE: Record<RealRulesAccount['venue'], string> = { popdex: 'PopDEX', manual: 'typed in by you', import: 'from a file' }

export function RealRulesCard() {
  const [data, setData] = useState<RealRules | null>(null)
  const [error, setError] = useState('')
  const load = () =>
    plan.real().then(
      (d) => {
        setData(d)
        setError('')
      },
      (err) => setError(errorMessage(err, 'Your real accounts could not be checked.')),
    )
  usePoll(load, 60_000, true)
  return (
    <Card className="mt-6 overflow-hidden">
      <CardHeader label="Your rules on your own accounts" title="Real money" actions={<RealBadge />} />
      <div className="px-5 pb-5">
        {error && (
          <div role="alert" className="mb-3 flex flex-wrap items-center justify-between gap-3 text-[13px] text-muted">
            <span>{error}{data && ' What is below is older.'}</span>
            <Button variant="secondary" size="lg" onClick={() => void load()}>Try again</Button>
          </div>
        )}
        {!data ? (
          !error && <Skeleton className="h-24 w-full" />
        ) : data.accounts.length === 0 ? (
          <div className="flex flex-wrap items-center justify-between gap-3">
            <p className="max-w-md text-[13.5px] leading-relaxed text-muted">Add a real account on My trades and Foretrade tells you here when it breaks one of your rules.</p>
            <Link to="/live" className={buttonClass('secondary', 'lg')}>Open My trades</Link>
          </div>
        ) : (
          <>
            <p className="text-[13px] leading-relaxed text-muted">Foretrade can’t hold back an order on your exchange. It only tells you when a rule is broken.</p>
            {data.accounts.map((a) => <Account key={a.id} account={a} rules={data.rules} />)}
          </>
        )}
      </div>
    </Card>
  )
}

function Account({ account: a, rules }: { account: RealRulesAccount; rules: number }) {
  const by = (level: Finding['level']) => a.findings.filter((f) => f.level === level)
  const [broken, unknown, kept] = [by('broken'), by('unknown'), by('ok')]
  return (
    <section aria-label={a.name} className="mt-4 border-t border-border pt-4">
      <h3 className="flex flex-wrap items-baseline gap-x-2 text-[15px] font-medium text-text">
        {a.name}
        <span className="text-[12.5px] font-normal text-muted">{VENUE[a.venue]}{a.syncedAt && ` · read ${timeAgo(a.syncedAt)}`}</span>
      </h3>
      {a.unread ? (
        <p className="mt-2 text-[13.5px] leading-relaxed text-text">Not checked. {a.unread}</p>
      ) : (
        <>
          <dl className="mt-3 grid grid-cols-2 gap-4">
            <Result label="Today" r={a.day} />
            <Result label="This week" r={a.week} />
          </dl>
          {rules === 0 && <p className="mt-3 text-[13px] text-muted">No rule is on, so there is nothing to check yet.</p>}
          {broken.length + unknown.length > 0 && (
            <ul className="mt-3 space-y-2.5">
              {broken.map((f) => <Line key={f.key} f={f} />)}
              {unknown.map((f) => <Line key={f.key} f={f} />)}
            </ul>
          )}
          {kept.length > 0 && (
            <details className="group mt-2">
              <summary className="flex min-h-11 cursor-pointer list-none items-center gap-1 text-[13px] [&::-webkit-details-marker]:hidden text-muted hover:text-text"><IconChevron size={14} className="transition-transform group-open:rotate-90" />{kept.length === a.findings.length ? 'All of your rules are kept' : `${kept.length} ${kept.length === 1 ? 'rule is' : 'rules are'} kept`}</summary>
              <ul className="mt-1 space-y-2.5">{kept.map((f) => <Line key={f.key} f={f} />)}</ul>
            </details>
          )}
        </>
      )}
    </section>
  )
}

const SAY: Record<Finding['level'], { word: string; tone: string; icon: ReactNode }> = {
  broken: { word: 'Broken', tone: 'text-down', icon: <IconAlert size={16} /> },
  unknown: { word: 'Not known', tone: 'text-muted', icon: <IconInfo size={16} /> },
  ok: { word: 'Kept', tone: 'text-up', icon: <IconCheck size={16} /> },
}

function Line({ f }: { f: Finding }) {
  const { word, tone, icon } = SAY[f.level]
  return (
    <li className="flex items-start gap-2.5 text-[13.5px] leading-snug">
      <span aria-hidden="true" className={cx('mt-px shrink-0', tone)}>{icon}</span>
      <span className="min-w-0">
        <span className="font-medium text-text">{RULES[f.key]?.name ?? f.key}</span> <span className={cx('text-[12.5px]', tone)}>{word}</span>
        <span className="block text-[13px] break-words text-muted">{f.text}</span>
      </span>
    </li>
  )
}

function Result({ label, r }: { label: string; r: RealResult }) {
  return (
    <div className="min-w-0">
      <dt className="label">{label}</dt>
      <dd>
        <span className="mt-1 block font-mono text-[17px] text-text tabular-nums">
          {r.pnl == null ? 'Not known' : `${r.estimated ? '≈ ' : ''}${fmtUsd(r.pnl, { sign: true, decimals: Math.abs(r.pnl) >= 100 ? 0 : 2 })}`}
        </span>
        {(r.note || r.estimated) && <span className="block text-[12px] leading-snug text-muted">{r.pnl != null && r.estimated ? 'Estimate. ' : ''}{r.note}</span>}
      </dd>
    </div>
  )
}
