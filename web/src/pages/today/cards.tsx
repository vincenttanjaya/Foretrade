// The cards of the Today page. Each reads its own section and draws itself, or nothing.
import { useRef, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { AssetIcon } from '../../components/ui/AssetIcon'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { Card } from '../../components/ui/Card'
import { IconAlert, IconArrowRight, IconBell, IconBolt, IconCalendar, IconCheck, IconForecast, IconHistory, IconIdea, IconNews, IconRules, IconSignal, IconTrade } from '../../components/ui/icons'
import { Skeleton } from '../../components/ui/Spinner'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { timeAgo } from '../../lib/format'
import { city, listed, today, when, type MarketHours, type TodayAction, type TodayItem, type TodayKey, type TodaySection } from '../../lib/today'
import { usePoll } from '../../lib/usePoll'
import { RealBadge } from '../live/PositionCard'

const MINUTE = 60_000

/** One section, read again every `ms`. What was read last stays when a later read fails. */
function useSection(key: TodayKey, ms: number) {
  const [section, setSection] = useState<TodaySection | null>(null)
  const [error, setError] = useState('')
  const sent = useRef(0) // a slow read answered after a newer one is dropped
  async function load() {
    const n = ++sent.current
    try {
      const next = await today.section(key)
      if (n !== sent.current) return
      setSection(next)
      setError('')
    } catch (err) {
      if (n === sent.current) setError(errorMessage(err, 'Something went wrong.'))
    }
  }
  usePoll(load, ms)
  return { section, error, load }
}

type Read = ReturnType<typeof useSection>

export function NowCard({ footer }: { footer?: (items: TodayItem[]) => ReactNode }) {
  const read = useSection('now', MINUTE)
  return (
    <Frame read={read} id="now" title="Now" always>
      {(s) => (
        <>
          {s.items.length > 0 ? <Items section={s} /> : <Quiet section={s} />}
          {footer?.(s.items)}
          {s.notes.map((n) => (
            <p key={n.text} className="border-t border-border px-4 py-3 text-[13px] leading-relaxed text-muted md:px-5">
              {n.text} {n.action && <More action={n.action} />}
            </p>
          ))}
        </>
      )}
    </Frame>
  )
}

/** Nothing to do, in one line, and what that is based on. Never when a source could not be read. */
function Quiet({ section }: { section: TodaySection }) {
  if (section.skipped.length > 0) return null
  return (
    <div className="flex items-start gap-3 px-4 pb-4 md:px-5">
      <span className="grid size-8 shrink-0 place-items-center rounded-full bg-up/10 text-up">
        <IconCheck size={17} />
      </span>
      <div className="min-w-0 pt-1">
        <p className="text-[15px] leading-snug font-medium">Nothing needs you right now.</p>
        {section.checked.length > 0 && <p className="mt-0.5 text-[13px] leading-snug text-muted">Checked {listed(section.checked)}.</p>}
      </div>
    </div>
  )
}

export function HappenedCard() {
  const read = useSection('happened', MINUTE)
  return (
    <Frame read={read} id="happened" title="Last 24 hours" link={{ label: 'All notifications', to: '/today?bell=open' }}>
      {(s) => s.items.length > 0 && <Items section={s} />}
    </Frame>
  )
}

export function ComingCard() {
  const read = useSection('coming', MINUTE)
  return (
    <Frame read={read} id="coming" title="Coming up" link={{ label: 'Calendar', to: '/calendar' }}>
      {(s) =>
        (s.items.length > 0 || s.markets.length > 0) && (
          <>
            {s.markets.length > 0 && <Markets hours={s.markets} />}
            {s.items.length > 0 && <Items section={s} />}
          </>
        )
      }
    </Frame>
  )
}

export function IdeasCard() {
  const read = useSection('ideas', 10 * MINUTE)
  return (
    <Frame read={read} id="ideas" title="Ideas" link={{ label: 'All ideas', to: '/ideas' }} quiet>
      {(s) =>
        s.items.length > 0 && (
          <>
            <p className="px-4 pb-2 text-[13px] leading-relaxed text-muted md:px-5">Good businesses that are cheap and under pressure. Each has the case against it on its page.</p>
            <Items section={s} />
          </>
        )
      }
    </Frame>
  )
}

/**
 * A card around one section: its heading, a placeholder while it is first read (none when `quiet`), what could not be read,
 * and a way to try again. It is not drawn when `children` has nothing to draw, unless it is there `always`.
 */
function Frame({ read, id, title, link, always, quiet, children }: {
  read: Read
  id: string
  title: string
  link?: TodayAction
  always?: boolean
  quiet?: boolean
  children: (s: TodaySection) => ReactNode
}) {
  const { section, error, load } = read
  if (!section && !error)
    return quiet ? null : (
      <div role="status" aria-label={`Loading ${title}`}>
        <Skeleton className="h-32 rounded-[14px]" />
      </div>
    )
  const body = section && children(section)
  if (section && !body && !always && section.skipped.length === 0) return null
  return (
    <Card>
      <section aria-labelledby={`today-${id}`}>
        <div className="flex min-h-12 items-center justify-between gap-3 px-4 pt-2 md:px-5">
          <h2 id={`today-${id}`} className="font-display text-[19px] font-medium">
            {title}
          </h2>
          {link && section && <More action={link} />}
        </div>
        {!section ? (
          <div role="alert" className="flex flex-wrap items-center justify-between gap-3 px-4 pt-1 pb-4 text-[13.5px] text-muted md:px-5">
            <span>This part didn't load. {error}</span>
            <Button variant="secondary" className="min-h-11" onClick={load}>
              Try again
            </Button>
          </div>
        ) : (
          <>
            {section.skipped.length > 0 && (
              <p role="status" className="flex items-start gap-2 px-4 pb-3 text-[13px] leading-relaxed text-text md:px-5">
                <IconAlert size={16} className="mt-0.5 shrink-0 text-accent-ink" />
                <span>Could not read {listed(section.skipped)} just now, so this is not complete. Trying again by itself.</span>
              </p>
            )}
            {error && (
              <p role="status" className="px-4 pb-3 text-[13px] text-muted md:px-5">
                Couldn't refresh. This is from {timeAgo(section.at)}.
              </p>
            )}
            {body}
          </>
        )}
      </section>
    </Card>
  )
}

const More = ({ action }: { action: TodayAction }) => (
  <Link to={action.to} className="inline-flex min-h-11 items-center gap-1 text-[13px] font-medium whitespace-nowrap text-accent-ink hover:underline">
    {action.label} <IconArrowRight size={14} />
  </Link>
)

function Items({ section }: { section: TodaySection }) {
  return (
    <>
      <ul className="divide-y divide-border border-t border-border">
        {section.items.map((i) => (
          <Row key={i.key} item={i} now={new Date(section.at)} />
        ))}
      </ul>
      {section.more > 0 && <p className="border-t border-border px-4 py-3 text-[13px] text-muted md:px-5">{section.more} more, less pressing than these.</p>}
    </>
  )
}

const ICONS: Record<string, typeof IconBell> = {
  exchange_key: IconAlert, access_token: IconAlert, server_gap: IconAlert, delivery_failed: IconAlert, delivery_stopped: IconAlert, backup: IconAlert,
  rule: IconRules, margin: IconAlert, unknown: IconAlert, stale: IconAlert, order_failed: IconAlert, break: IconAlert, funding: IconAlert, forecast: IconForecast, forecast_completed: IconForecast, forecast_failed: IconForecast,
  forecast_resolved: IconForecast, brief: IconNews, schedule: IconBolt, workflow: IconBolt, workflow_research: IconBolt, result: IconTrade, macro: IconCalendar, script_alert: IconSignal, odds_alert: IconSignal,
  reason_broken: IconIdea, reason_due: IconIdea,
}

/** One item. The whole row leads to its action. */
function Row({ item: i, now }: { item: TodayItem; now: Date }) {
  const Icon = ICONS[i.kind] ?? (i.at && new Date(i.at) < now ? IconHistory : IconBell)
  const danger = i.level === 'danger'
  const tone = danger ? 'text-down' : i.level === 'careful' ? 'text-accent-ink' : 'text-muted'
  return (
    <li className="relative flex gap-3 px-4 py-3.5 transition-colors hover:bg-surface-2/60 md:px-5">
      {i.level !== 'info' && <span aria-hidden="true" className={cx('absolute inset-y-2.5 left-0 w-[3px] rounded-r-full', danger ? 'bg-down' : 'bg-accent')} />}
      {i.symbol ? (
        <AssetIcon symbol={i.symbol} size={32} className="shrink-0" />
      ) : (
        <span className={cx('grid size-8 shrink-0 place-items-center rounded-full bg-surface-2', tone)}>
          <Icon size={17} />
        </span>
      )}
      <div className="min-w-0 flex-1">
        <div className="flex items-start justify-between gap-3">
          <p className="min-w-0 text-[15px] leading-snug font-medium text-pretty [overflow-wrap:anywhere]">
            {danger && <span className="sr-only">Danger: </span>}
            {i.text}
          </p>
          {i.value && i.kind !== 'idea' && <span className={cx('shrink-0 font-mono text-[14px] font-semibold tabular-nums', i.level === 'info' ? 'text-text' : tone)}>{i.value}</span>}
        </div>
        {i.detail && <p className="mt-0.5 text-[13px] leading-snug text-pretty text-muted [overflow-wrap:anywhere]">{i.detail}</p>}
        <div className="mt-1.5 flex flex-wrap items-center gap-x-2.5 gap-y-1 text-[12.5px] text-muted">
          {i.account === 'real' && <RealBadge />}
          {i.account === 'paper' && <Badge tone="accent">Paper</Badge>}
          {i.kind === 'idea' && <Badge>{i.value}</Badge>}
          {i.at && <time dateTime={i.at}>{new Date(i.at) > now ? (i.kind === 'rule' ? `until ${when(i.at, now)}` : when(i.at, now)) : i.kind === 'stale' ? `read ${timeAgo(i.at)}` : timeAgo(i.at)}</time>}
          {i.action && (
            <Link
              to={i.action.to}
              aria-label={`${i.action.label}: ${i.text}`}
              className="inline-flex items-center gap-1 font-medium text-accent-ink after:absolute after:inset-0 focus-visible:outline-none focus-visible:after:rounded-lg focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-accent-ink"
            >
              {i.action.label} <IconArrowRight size={13} />
            </Link>
          )}
        </div>
      </div>
    </li>
  )
}

/** The exchanges' regular hours, on the user's own clock. */
function Markets({ hours }: { hours: MarketHours[] }) {
  return (
    <div className="px-4 pb-4 md:px-5">
      <ul aria-label="Stock exchanges" className="grid grid-cols-2 gap-x-4 gap-y-2.5 sm:grid-cols-3">
        {hours.map((h) => (
          <li key={h.venue} className="flex min-w-0 items-start gap-2 text-[13px] leading-snug">
            <span aria-hidden="true" className={cx('mt-[5px] size-2 shrink-0 rounded-full', h.open ? 'bg-up' : 'border border-muted')} />
            <span className="min-w-0">
              <span className="font-medium">{city(h.venue)}</span>
              <span className="block text-muted">
                {h.open ? 'Open' : h.dayOff ? 'No trading today' : 'Closed'}
                {h.changesAt && `, ${h.open ? 'closes' : 'opens'} ${when(h.changesAt)}`}
              </span>
            </span>
          </li>
        ))}
      </ul>
      {hours.some((h) => !h.open) && (
        <p className="mt-3 text-[12.5px] leading-relaxed text-muted">Perps keep trading while the exchange behind them is closed, and can jump when it opens.</p>
      )}
    </div>
  )
}
