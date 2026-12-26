import { useEffect, useId, useState, type FormEvent, type ReactNode } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router'
import { PageHeader } from '../../components/layout/AppShell'
import { AssetIcon } from '../../components/ui/AssetIcon'
import { Button, buttonClass } from '../../components/ui/Button'
import { Card } from '../../components/ui/Card'
import { EmptyState } from '../../components/ui/EmptyState'
import { IconAlert, IconTrade } from '../../components/ui/icons'
import { Input, Select } from '../../components/ui/Input'
import { Skeleton } from '../../components/ui/Spinner'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtDate, fmtLevelPrice, fmtPct, fmtUsd } from '../../lib/format'
import {
  DAYS,
  DOWNS,
  fmtShare,
  fmtTimes,
  holdPlan,
  readQuery,
  STEPS,
  ticketPath,
  writeQuery,
  type HoldGroup,
  type HoldOption,
  type HoldPlan,
  type HoldQuery,
} from '../../lib/hold'
import { useInstruments } from '../../lib/instruments'
import { SurvivalChart } from './SurvivalChart'

const usd = (x: number) => fmtUsd(x, { decimals: Math.abs(x) >= 100 || Number.isInteger(x) ? 0 : 2 })
const signed = (x: number) => fmtUsd(x, { decimals: Math.abs(x) >= 100 || Number.isInteger(x) ? 0 : 2, sign: true })
const EXAMPLES = ['ADBE', 'NKE', 'INTC', 'META', 'PYPL']

/** "/hold": what past holds of a stock came to at each leverage, and the same idea put on so that it outlasts them. */
export function HoldPage() {
  const [params, setParams] = useSearchParams()
  const location = useLocation()
  const [q, setQ] = useState<HoldQuery>(() => readQuery(params))
  const [plan, setPlan] = useState<{ key: string; plan: HoldPlan } | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [attempt, setAttempt] = useState(0)
  const key = writeQuery(q)

  // The form leads and the URL follows it. Only a link from elsewhere (no `own` state) sets the form.
  const own = (location.state as { own?: boolean } | null)?.own === true
  useEffect(() => {
    if (!own) setQ(readQuery(params))
  }, [location.key])

  useEffect(() => {
    const ctrl = new AbortController()
    // A slider moves many times a second: the URL and the API get its resting place.
    const timer = setTimeout(
      () => {
        setParams(key, { replace: true, state: { own: true } })
        if (!q.symbol) return
        holdPlan(q, ctrl.signal).then(
          (p) => {
            setPlan({ key, plan: p })
            setError(null)
          },
          (err) => {
            if (!ctrl.signal.aborted) setError(errorMessage(err, 'The history could not be read. Please try again.'))
          },
        )
      },
      plan ? 350 : 0,
    )
    return () => {
      clearTimeout(timer)
      ctrl.abort()
    }
  }, [key, attempt])

  const set = (patch: Partial<HoldQuery>) => {
    setError(null)
    setQ((old) => ({ ...old, ...patch }))
  }
  // Prices, the size and the drawdown belong to one stock.
  const setSymbol = (symbol: string) => symbol !== q.symbol && set({ symbol, times: null, target: null, wrong: null, down: null })
  const shown = plan && plan.plan.symbol === q.symbol ? plan.plan : null // the last answer stays, dimmed, while the next one loads
  const loading = q.symbol !== '' && !error && plan?.key !== key

  return (
    <div className="mx-auto max-w-6xl px-4 pt-6 pb-12 md:px-8 md:pt-10 max-md:[&>header]:mb-4">
      {/* On a phone the answer and its curve fit the first screen, so the subtitle waits for a wider one. */}
      <PageHeader title="Would you still be in it?" subtitle={<span className="hidden md:inline">What past holds came to at your leverage, and how to put the same idea on so that it lasts.</span>} />
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <SymbolField value={q.symbol} onChange={setSymbol} />
        <Choice
          label="Side"
          value={q.side}
          onChange={(side) => set({ side, target: null, wrong: null })}
          items={[
            { value: 'long', label: 'Long' },
            { value: 'short', label: 'Short' },
          ]}
        />
      </div>

      {!q.symbol ? (
        <EmptyState
          icon={<IconTrade size={20} />}
          title="Which stock do you want to hold?"
          description="Type a ticker, or look at one that has been under pressure before."
          action={
            <div className="flex flex-wrap justify-center gap-2">
              {EXAMPLES.map((s) => (
                <Button key={s} variant="secondary" className="h-11" onClick={() => setSymbol(s)}>
                  {s}
                </Button>
              ))}
            </div>
          }
        />
      ) : (
        <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_340px] lg:items-start">
          <div className="min-w-0 space-y-4">
            {error && (
              <div role="alert" className="card flex flex-wrap items-center gap-x-4 gap-y-2 px-5 py-4 text-sm text-down">
                <IconAlert size={18} className="shrink-0" />
                <span className="min-w-0 flex-1">{error === 'Unknown symbol.' ? `${q.symbol} is not a ticker with a price history. Type the ticker, such as ADBE for Adobe.` : error}</span>
                <Button variant="secondary" className="h-11" onClick={() => (setError(null), setAttempt((n) => n + 1))}>
                  Try again
                </Button>
              </div>
            )}
            {shown ? <Answer plan={shown} busy={loading} stale={error != null} /> : !error && <AnswerSkeleton />}
          </div>
          <Card className="p-5 lg:sticky lg:top-4 lg:row-span-2">
            <Controls q={q} plan={shown} set={set} />
          </Card>
          {shown && shown.all.n > 0 && (
            <div className={cx('min-w-0 space-y-4', (loading || error) && 'pointer-events-none opacity-60')} aria-busy={loading}>
              <Options plan={shown} />
              <Lasting plan={shown} />
              <TimeCost plan={shown} />
              <HowWorked plan={shown} />
            </div>
          )}
        </div>
      )}
    </div>
  )
}

/** The answer in a sentence, then the curve it comes from. */
function Answer({ plan: p, busy, stale }: { plan: HoldPlan; busy: boolean; stale: boolean }) {
  const { now, more } = p.setup
  const group = p.basis === 'down' ? p.down : p.all
  const other = p.basis === 'down' ? p.all : p.down
  const at = (g: HoldGroup) => g.rungs.filter((r) => r.leverage <= p.setup.effective + 1e-6).at(-1)
  const [mine, theirs] = [at(group), at(other)]
  const below = `${Math.round(p.downPct)}% or more below the 52-week high`
  return (
    <Card aria-busy={busy} className={cx('p-5 transition-opacity', (busy || stale) && 'opacity-60')}>
      <div className="mb-3 flex flex-wrap items-center gap-x-2.5 gap-y-1 text-[13px] text-muted">
        <AssetIcon symbol={p.symbol} name={p.name} size={24} />
        <span className="font-medium text-text">{p.name || p.symbol}</span>
        <span>
          {fmtLevelPrice(p.price)}
          {!p.priceLive && ' at the last close'}, {fmtPct(p.downNowPct, { decimals: 0 })} below its 52-week high
        </span>
      </div>
      <div aria-live="polite">
        <p className="font-display text-[22px] leading-snug font-medium text-pretty text-text md:text-[26px]">{p.answer[0]}</p>
        {p.answer.slice(1).map((line) => (
          <p key={line} className="mt-1.5 text-[15px] leading-relaxed text-pretty text-text">
            {line}
          </p>
        ))}
      </div>
      {group.n > 0 && (
        <>
          <div className="mt-5">
            <SurvivalChart
              group={group}
              title={`Past ${p.days}-day ${p.side === 'long' ? 'holds' : 'shorts'} liquidated`}
              points={[{ leverage: p.setup.effective, pct: now.liquidatedPct }, ...(more ? [{ leverage: more.effective, pct: more.rung.liquidatedPct }] : [])]}
            />
          </div>
          <p className="mt-3 text-[13px] leading-relaxed text-muted">
            From {group.n.toLocaleString('en-US')} past starts, worth about {group.separate} separate holds
            {group.thin ? ', which is too few to lean on' : ''}. The band is the 95% range for that many. Past frequency is not a forecast.
          </p>
          {mine && theirs && other.n > 0 && (
            <p className="mt-1.5 text-[13px] leading-relaxed text-muted">
              At {fmtTimes(mine.leverage)}, {fmtShare(theirs.liquidatedPct)} of {p.basis === 'down' ? 'all starts, whatever the price was,' : `the starts ${below}`} were liquidated
              {p.basis === 'all' && other.thin ? ` (only about ${other.separate} separate holds)` : ''}.
            </p>
          )}
        </>
      )}
    </Card>
  )
}

function AnswerSkeleton() {
  return (
    <Card className="p-5" aria-busy="true">
      <p role="status" className="sr-only">
        Playing every past start day
      </p>
      <Skeleton className="h-5 w-52" />
      <Skeleton className="mt-4 h-7 w-full" />
      <Skeleton className="mt-2 h-7 w-2/3" />
      <Skeleton className="mt-6 h-52 w-full" />
    </Card>
  )
}

/** Everything the answer depends on. */
function Controls({ q, plan, set }: { q: HoldQuery; plan: HoldPlan | null; set: (patch: Partial<HoldQuery>) => void }) {
  const cap = plan?.terms.maxLeverage ?? 20
  const leverage = Math.min(q.leverage, cap)
  const times = Math.min(q.times ?? leverage, leverage)
  const day = DAYS.reduce((best, d, i) => (Math.abs(d - q.days) < Math.abs(DAYS[best] - q.days) ? i : best), 0)
  const sign = q.side === 'long' ? 1 : -1
  const price = plan?.price
  const high = plan?.history.high52w
  const s = plan?.setup
  // At the full setting the venue's tiers decide what the money carries, which is less than money × leverage for a big one.
  const size = q.times == null && s && s.money === q.money && s.leverage === leverage ? s.exposure : times * q.money
  return (
    <div className="space-y-5">
      <NumberField label="Most you will lose on this idea" value={q.money} min={10} max={10_000_000} prefix="$" onChange={(money) => money != null && set({ money })} />
      <Slider
        label="Leverage setting"
        value={leverage}
        min={1}
        max={cap}
        text={`${leverage}×`}
        hint={plan ? `Up to ${cap}× on ${plan.terms.venue}${plan.termsListed ? '' : ' for large US stocks'}, terms of ${fmtDate(plan.terms.asOf)}` : undefined}
        onChange={(v) => set({ leverage: v, times: q.times != null && q.times < v ? q.times : null })}
      />
      {leverage > 1 && (
        <Slider
          label="Position size"
          value={times}
          min={0.5}
          max={leverage}
          step={0.5}
          text={`${usd(size)}, ${fmtTimes(size / q.money)} your money`}
          hint={
            !s || s.leverage !== leverage
              ? undefined
              : s.mode === 'cross'
                ? `All ${usd(s.money)} stands behind it`
                : `${usd(s.behind)} of margin stands behind it${s.spare > 0 ? `, ${usd(s.spare)} does not until you add it` : ''}`
          }
          onChange={(v) => set({ times: v >= leverage ? null : v })}
        />
      )}
      <Slider label="How long you will hold" value={day} min={0} max={DAYS.length - 1} text={`${q.days} days`} onChange={(i) => set({ days: DAYS[i] })} />
      <div>
        <span className="label mb-1.5 block">Margin mode</span>
        <Choice
          label="Margin mode"
          value={q.mode}
          onChange={(mode) => set({ mode })}
          className="w-full"
          items={[
            { value: 'isolated', label: 'Isolated' },
            { value: 'cross', label: 'Cross' },
          ]}
        />
      </div>
      <div className="space-y-4 border-t border-border pt-5">
        <NumberField
          label="Price that proves you right"
          value={q.target}
          prefix="$"
          placeholder="Optional"
          optional
          onChange={(target) => set({ target })}
        />
        {price != null && (
          <div className="-mt-2 flex flex-wrap gap-2">
            {[0.1, 0.2, 0.3].map((move) => (
              <Chip key={move} onClick={() => set({ target: tidy(price * (1 + sign * move)) })}>
                {fmtPct(sign * move * 100, { sign: true, decimals: 0 })}
              </Chip>
            ))}
            {sign > 0 && high != null && high > price * 1.01 && <Chip onClick={() => set({ target: tidy(high) })}>52-week high</Chip>}
          </div>
        )}
        <NumberField
          label="Price that proves you wrong"
          value={q.wrong}
          prefix="$"
          placeholder={plan?.wrongAssumed && plan.wrong > 0 ? `${fmtLevelPrice(plan.wrong).slice(1)} used` : 'Optional'}
          hint={plan?.wrongAssumed && plan.wrong > 0 ? `Without one, ${fmtLevelPrice(plan.wrong)}: 4 of 5 past holds never reached it.` : undefined}
          optional
          onChange={(wrong) => set({ wrong })}
        />
        <div className="grid grid-cols-2 gap-3">
          <PickField label="Staged in" value={q.steps} onChange={(v) => set({ steps: Number(v) })} items={STEPS.map((n) => ({ value: n, label: `${n} steps` }))} />
          <PickField
            label="Already down"
            value={q.down ?? ''}
            onChange={(v) => set({ down: v === '' ? null : Number(v) })}
            items={[{ value: '', label: `As now${plan && q.down == null ? ` (${plan.downPct}%+)` : ''}` }, ...DOWNS.map((n) => ({ value: n, label: `${n}% or more` }))]}
          />
        </div>
      </div>
    </div>
  )
}

/** A price typed for the user: at most the cents they would type. */
const tidy = (p: number) => Number(p.toPrecision(p >= 1000 ? 6 : 5))

const names = (o: HoldOption, p: HoldPlan): { title: string; what: string } => {
  const buy = p.side === 'long' ? 'Buy' : 'Sell'
  switch (o.key) {
    case 'all_in':
      return { title: `All of it at ${p.setup.leverage}×`, what: `${buy} ${usd(o.notional)} now with ${usd(o.money)} behind it.` }
    case 'yours':
      return { title: 'Your setup', what: `${buy} ${usd(o.notional)} now with ${usd(o.money)} behind it, ${p.setup.mode}.` }
    case 'lower':
      return { title: `Lower, ${fmtTimes(o.effective)}`, what: `${buy} ${usd(o.notional)} now: the most that 19 of 20 past holds outlasted.` }
    case 'staged':
      return { title: `In ${o.levels.length} steps`, what: `The same ${usd(o.notional)} in equal parts from today’s price towards ${fmtLevelPrice(p.wrong)}, the next one only if the price gets there.` }
    case 'stop':
      return { title: 'With a stop', what: `${buy} ${usd(o.notional)} now and leave at ${fmtLevelPrice(o.stop)}, where you are wrong.` }
    case 'one':
      return { title: 'No leverage', what: `${buy} ${usd(o.notional)} now, all of it paid for.` }
  }
}

function Options({ plan: p }: { plan: HoldPlan }) {
  return (
    <section aria-label="Ways to put it on">
      <h2 className="font-display text-[22px] font-medium text-text">The same idea, put on differently</h2>
      <p className="mt-1 mb-3 text-[13.5px] leading-relaxed text-muted">
        Each can lose at most the money behind it. Played on the same past starts, costs included.
      </p>
      <ul className="grid gap-3 sm:grid-cols-2">
        {p.options.map((o) => (
          <OptionCard key={o.key} plan={p} option={o} />
        ))}
      </ul>
      {!p.tradable && (
        <p className="mt-3 text-[13px] leading-relaxed text-muted">
          {p.symbol} has no market in this app, so there is no paper ticket to fill. The figures use {p.terms.venue}’s terms for large US stocks; check the ones where you trade it.
        </p>
      )}
    </section>
  )
}

function OptionCard({ plan: p, option: o }: { plan: HoldPlan; option: HoldOption }) {
  const { title, what } = names(o, p)
  const gone = o.past.survivedPct < 50
  const away = (x: number) => `${fmtLevelPrice(x)} (${fmtPct((x / p.price - 1) * 100, { sign: true, decimals: 1 })})`
  return (
    <li className="card flex flex-col p-4">
      <h3 className="text-[15px] font-semibold text-text">{title}</h3>
      <p className="mt-0.5 text-[13px] leading-snug text-muted">{what}</p>
      <p className="mt-3 flex items-baseline gap-2">
        <span className={cx('text-[26px] leading-none font-semibold tracking-tight tabular-nums', gone ? 'text-down' : 'text-text')}>{fmtShare(o.past.survivedPct)}</span>
        <span className="text-[13px] text-muted">
          survived {p.days} days
          {o.past.stoppedPct > 0 && `, ${fmtShare(o.past.stoppedPct)} left at the stop`}
        </span>
      </p>
      <dl className="mt-3 mb-4 space-y-1.5 text-[13px]">
        <Row label={o.key === 'staged' ? 'Liquidated at, all steps in' : 'Liquidated at'}>{o.liquidation == null ? 'No price does it' : away(o.liquidation)}</Row>
        {o.liquidation != null && o.liquidatedEnd != null && Math.abs(o.liquidatedEnd / o.liquidation - 1) > 0.0005 && (
          <Row label={`After ${p.days} days of funding`}>{away(o.liquidatedEnd)}</Row>
        )}
        {o.stopLossUsd != null && <Row label="Lost at the stop">{usd(-o.stopLossUsd)}</Row>}
        <Row label="Worst past hold">{usd(o.past.worstUsd)}</Row>
        <Row label="Middle past hold">{signed(o.past.medianUsd)}</Row>
        <Row label="Ended in profit">{fmtShare(o.past.wonPct)}</Row>
        <Row label={`Cost of ${p.days} days`}>
          {o.costUsd < 0 && 'earns '}
          {usd(Math.abs(o.costUsd))} ({fmtPct(Math.abs(o.costPct), { decimals: 1 })})
        </Row>
        {p.target != null && (
          <>
            <Row label={`At ${fmtLevelPrice(p.target)} by then`}>{signed(o.atTarget ?? NaN)}</Row>
            <Row label="If it takes twice as long">{signed(o.twiceAsLong ?? NaN)}</Row>
            {o.atTargetFull != null && <Row label="The same, all steps in">{signed(o.atTargetFull)}</Row>}
          </>
        )}
        {o.pastTwice && <Row label={`Survived ${o.pastTwice.days} days`}>{fmtShare(o.pastTwice.survivedPct)}</Row>}
      </dl>
      {o.levels.length > 0 && (
        <ol aria-label="Steps" className="mb-4 divide-y divide-border rounded-lg bg-surface-2 px-3 text-[13px]">
          {o.levels.map((l, i) => (
            <li key={i} className="flex min-h-11 items-center justify-between gap-3">
              <span className="text-muted">{i === 0 ? 'Now' : `At ${fmtLevelPrice(l.price)}`}</span>
              <span className="font-mono tabular-nums">{usd(l.usd)}</span>
              {p.tradable && i > 0 && (
                <Link to={ticketPath(p, o, i)} className="-mr-3 inline-flex min-h-11 items-center px-3 text-accent-ink hover:underline" aria-label={`Paper limit order for step ${i + 1}`}>
                  Limit
                </Link>
              )}
            </li>
          ))}
        </ol>
      )}
      {p.tradable && (
        <Link to={ticketPath(p, o)} className={buttonClass('secondary', 'md', 'mt-auto h-11 w-full')} aria-label={`Use this plan on paper: ${title}`}>
          {o.levels.length ? 'Use step 1 on paper' : 'Use this plan on paper'}
        </Link>
      )}
    </li>
  )
}

function Lasting({ plan: p }: { plan: HoldPlan }) {
  const group = p.basis === 'down' ? p.down : p.all
  return (
    <Card className="p-5">
      <h2 className="font-display text-[19px] font-medium text-text">Money it took to last</h2>
      <p className="mt-1 text-[13px] leading-relaxed text-muted">
        Behind {usd(p.setup.exposure)} for {p.days} days. The setting only says how much margin the venue asks for; how far the price can go depends on all the money behind the position.
      </p>
      <Table
        className="mt-3"
        head={['Past holds outlasted', 'Money behind it', 'Effective leverage']}
        rows={p.collateral.map((c) => [
          c.survivedPct === 100 ? `All, even ${fmtDate(group.worst)}` : `${c.survivedPct}%`,
          usd(c.usd),
          c.leverage < 1 ? 'under 1×' : `${fmtTimes(c.leverage)}`,
        ])}
      />
    </Card>
  )
}

function TimeCost({ plan: p }: { plan: HoldPlan }) {
  const c = p.cost
  const money = (x: number) => (x < 0 ? `${usd(-x)} received` : usd(x))
  const received = c.average < 0
  const share = (pct: number) => (pct < 0 ? `earns ${fmtPct(-pct, { decimals: 1 })}` : fmtPct(pct, { decimals: 1 }))
  return (
    <Card className="p-5">
      <h2 className="font-display text-[19px] font-medium text-text">What {p.days} days cost</h2>
      <p className="mt-1 text-[13px] leading-relaxed text-muted">
        Funding on {usd(p.setup.exposure)}, {received ? 'mostly received here, and settled' : 'taken'} every hour {received ? 'on' : 'from'} the money behind it{p.funding.assumed ? `. No rate could be read, so ${p.terms.venue}’s base rate stands in` : ''}. Leverage does not change the
        dollars, only how much of your money they are.
      </p>
      <dl className="mt-3 space-y-1.5 text-[13px]">
        {!p.funding.assumed && <Row label="At the rate now">{money(c.now)}</Row>}
        <Row label={p.funding.assumed ? 'At the base rate' : 'At the 30-day average'}>{money(c.average)}</Row>
        {!p.funding.assumed && <Row label="If it stays at its dearest (1 hour in 10)">{money(c.high)}</Row>}
        <Row label="Fees, in and out">{usd(c.fees)}</Row>
        <Row label={c.breakEvenPct < 0 ? 'Move against you it pays for' : 'Move you need to break even'}>{fmtPct(Math.abs(c.breakEvenPct), { decimals: 2 })}</Row>
      </dl>
      <Table
        className="mt-4"
        head={['Effective leverage', 'Of your money, average', 'At the dearest rate']}
        rows={c.ofMargin.map((m) => [fmtTimes(m.leverage), share(m.averagePct), share(m.highPct)])}
      />
    </Card>
  )
}

function HowWorked({ plan: p }: { plan: HoldPlan }) {
  const table = (g: HoldGroup, title: string) =>
    g.n > 0 && (
      <div>
        <h3 className="mt-4 text-[13px] font-semibold text-text">{title}</h3>
        <Table
          className="mt-1.5"
          head={['Leverage', 'Liquidated', '95% range', 'Would have won']}
          rows={g.rungs.map((r) => [fmtTimes(r.leverage), fmtShare(r.liquidatedPct), `${Math.round(r.lowPct)}–${Math.round(r.highPct)}%`, r.wonLaterPct == null ? '—' : fmtShare(r.wonLaterPct)])}
        />
      </div>
    )
  return (
    <details className="card px-5">
      <summary className="flex min-h-12 items-center text-[14px] font-medium text-text">How this is worked out, and every number</summary>
      <ul className="list-disc space-y-1.5 pl-4 text-[13px] leading-relaxed text-muted">
        {p.notes.map((n) => (
          <li key={n}>{n}</li>
        ))}
      </ul>
      {table(p.all, `All ${p.all.n.toLocaleString('en-US')} starts`)}
      {table(p.down, `${p.down.n.toLocaleString('en-US')} starts ${Math.round(p.downPct)}% or more below the 52-week high`)}
      <div className="h-5" />
    </details>
  )
}

// ── Small parts ─────────────────────────────────────────────────────────────

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex items-baseline justify-between gap-3">
      <dt className="text-muted">{label}</dt>
      <dd className="text-right font-mono text-[12.5px] text-text tabular-nums">{children}</dd>
    </div>
  )
}

function Table({ head, rows, className }: { head: string[]; rows: string[][]; className?: string }) {
  return (
    <table className={cx('w-full text-[13px]', className)}>
      <thead>
        <tr className="border-b border-border text-left text-[12px] text-muted">
          {head.map((h, i) => (
            <th key={h} scope="col" className={cx('py-1.5 align-bottom font-medium', i ? 'pl-3 text-right' : '')}>
              {h}
            </th>
          ))}
        </tr>
      </thead>
      <tbody className="divide-y divide-border">
        {rows.map((r) => (
          <tr key={r[0]}>
            {r.map((v, i) =>
              i === 0 ? (
                <th key={i} scope="row" className="py-2 text-left font-normal text-text">
                  {v}
                </th>
              ) : (
                <td key={i} className="py-2 pl-3 text-right font-mono text-[12.5px] tabular-nums">
                  {v}
                </td>
              ),
            )}
          </tr>
        ))}
      </tbody>
    </table>
  )
}

function Slider({ label, value, min, max, step = 1, text, hint, onChange }: { label: string; value: number; min: number; max: number; step?: number; text: string; hint?: string; onChange: (v: number) => void }) {
  const id = useId()
  return (
    <div>
      <div className="flex items-baseline justify-between gap-3">
        <label htmlFor={id} className="label">
          {label}
        </label>
        <output htmlFor={id} className="text-right font-mono text-[13.5px] font-medium tabular-nums">
          {text}
        </output>
      </div>
      <input
        id={id}
        type="range"
        min={min}
        max={max}
        step={step}
        value={value}
        aria-valuetext={text}
        aria-describedby={hint ? `${id}-hint` : undefined}
        onChange={(e) => onChange(Number(e.target.value))}
        className="block h-11 w-full cursor-pointer accent-accent"
      />
      {hint && (
        <p id={`${id}-hint`} className="-mt-1 text-[12px] leading-snug text-muted">
          {hint}
        </p>
      )}
    </div>
  )
}

function NumberField({ label, value, onChange, prefix, hint, placeholder, optional, min = 1e-9, max = 1e9 }: {
  label: string
  value: number | null
  onChange: (v: number | null) => void
  prefix?: string
  hint?: string
  placeholder?: string
  optional?: boolean
  min?: number
  max?: number
}) {
  const id = useId()
  const [text, setText] = useState(value == null ? '' : String(value))
  const read = (t: string) => (t.trim() === '' ? null : Number(t))
  // A value set elsewhere (a chip, a link) replaces what was typed; the field's own edits already match.
  const [last, setLast] = useState(value)
  if (value !== last) {
    setLast(value)
    if (read(text) !== value) setText(value == null ? '' : String(value))
  }
  const n = read(text)
  const wrong = n == null ? !optional : !(n >= min && n <= max)
  return (
    <div>
      <label htmlFor={id} className="label mb-1.5 block">
        {label}
      </label>
      <div className="relative">
        {prefix && (
          <span aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 font-mono text-sm text-muted">
            {prefix}
          </span>
        )}
        <Input
          id={id}
          type="number"
          inputMode="decimal"
          step="any"
          min={min}
          placeholder={placeholder}
          value={text}
          onChange={(e) => {
            setText(e.target.value)
            const v = read(e.target.value)
            if (v == null ? optional : v >= min && v <= max) onChange(v)
          }}
          aria-invalid={wrong || undefined}
          aria-describedby={hint || wrong ? `${id}-hint` : undefined}
          className={cx('h-11 font-mono text-[16px] tabular-nums', prefix && 'pl-7')}
        />
      </div>
      {(hint || wrong) && (
        <p id={`${id}-hint`} className={cx('mt-1.5 text-[12px] leading-snug', wrong ? 'text-down' : 'text-muted')}>
          {wrong ? (max < 1e9 ? `From ${usd(min)} to ${usd(max)}.` : 'Type a price.') : hint}
        </p>
      )}
    </div>
  )
}

function PickField({ label, value, items, onChange }: { label: string; value: number | string; items: { value: number | string; label: string }[]; onChange: (v: string) => void }) {
  const id = useId()
  return (
    <div className="min-w-0">
      <label htmlFor={id} className="label mb-1.5 block">
        {label}
      </label>
      <Select id={id} value={value} onChange={(e) => onChange(e.target.value)} className="h-11">
        {items.every((i) => i.value !== value) && <option value={value}>{value}</option>}
        {items.map((i) => (
          <option key={i.value} value={i.value}>
            {i.label}
          </option>
        ))}
      </Select>
    </div>
  )
}

/** Tabs at a thumb's size. */
function Choice<T extends string>({ label, value, items, onChange, className }: { label: string; value: T; items: { value: T; label: string }[]; onChange: (v: T) => void; className?: string }) {
  return (
    <div role="group" aria-label={label} className={cx('inline-flex rounded-lg border border-border bg-surface-2 p-0.5', className)}>
      {items.map((i) => (
        <button
          key={i.value}
          type="button"
          aria-pressed={i.value === value}
          onClick={() => onChange(i.value)}
          className={cx(
            'h-11 flex-1 rounded-md px-4 text-[14px] font-medium transition-colors',
            i.value === value ? 'bg-surface text-text shadow-[0_1px_2px_rgb(0_0_0/0.08)]' : 'text-muted hover:text-text',
          )}
        >
          {i.label}
        </button>
      ))}
    </div>
  )
}

function Chip({ onClick, children }: { onClick: () => void; children: ReactNode }) {
  return (
    <button type="button" onClick={onClick} className="h-11 rounded-lg border border-border px-3 font-mono text-[12.5px] text-muted transition-colors hover:border-muted/50 hover:bg-surface-2 hover:text-text">
      {children}
    </button>
  )
}

/** A ticker, or the name of a stock the app lists. It is read on Enter, on leaving the field, or with the button. */
function SymbolField({ value, onChange }: { value: string; onChange: (symbol: string) => void }) {
  const id = useId()
  const { rows } = useInstruments()
  const [text, setText] = useState(value)
  const [last, setLast] = useState(value)
  if (value !== last) {
    setLast(value)
    setText(value)
  }
  const commit = () => {
    const typed = text.trim().toUpperCase()
    if (!typed) return setText(value)
    const named = rows.some((r) => r.symbol === typed) || typed.length < 3 ? undefined : rows.find((r) => r.name.toUpperCase().startsWith(typed))
    const symbol = named?.symbol ?? typed
    setText(symbol)
    onChange(symbol)
  }
  return (
    <form
      role="search"
      className="flex min-w-0 flex-1 gap-2 sm:max-w-xs"
      onSubmit={(e: FormEvent) => {
        e.preventDefault()
        commit()
      }}
    >
      <label htmlFor={id} className="sr-only">
        Stock
      </label>
      <Input
        id={id}
        list={`${id}-list`}
        value={text}
        onChange={(e) => setText(e.target.value)}
        onBlur={commit}
        placeholder="Ticker, such as ADBE"
        autoCapitalize="characters"
        autoComplete="off"
        spellCheck={false}
        enterKeyHint="go"
        className="h-12 text-[16px] font-medium"
      />
      <datalist id={`${id}-list`}>
        {rows.map((r) => (
          <option key={r.symbol} value={r.symbol}>
            {r.name}
          </option>
        ))}
      </datalist>
      {text.trim().toUpperCase() !== value && text.trim() !== '' && (
        <Button type="submit" className="h-12">
          Check
        </Button>
      )}
    </form>
  )
}
