// The agent's cards about the user's own desk: exits and closes of a paper position, a watchlist entry, a rule, a journal
// note, and the holding plan. A card says what will change and changes nothing until its button is pressed; none of them
// can touch a real position. What the buttons send is in lib/deskCards.ts.
import { useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { AssetIcon } from '../../components/ui/AssetIcon'
import { Badge } from '../../components/ui/Badge'
import { Button, buttonClass } from '../../components/ui/Button'
import { Card } from '../../components/ui/Card'
import { IconAlert, IconArrowRight, IconCheck } from '../../components/ui/icons'
import { sendClose, sendExits, sendNote, sendRule, type CloseCardData, type DeskCard, type ExitLevels, type ExitsCardData, type HoldPlanCardData, type NoteCardData, type RuleCardData, type WatchCardData } from '../../lib/deskCards'
import { errorMessage } from '../../lib/errors'
import { planText, rungsOf } from '../../lib/exits'
import { fmtDate, fmtPct, fmtPrice, fmtQty, fmtUsd } from '../../lib/format'
import { fmtShare, fmtTimes, holdPath, ticketLink } from '../../lib/hold'
import { FEELINGS, MISTAKES, RATINGS } from '../../lib/journal'
import { RULES, ruleValue, type Rule } from '../../lib/plan'
import { usePortfolio } from '../../lib/portfolio'
import type { Portfolio, Trade } from '../../lib/types'
import { watch } from '../../lib/watch'

export function DeskCardView({ card }: { card: DeskCard }) {
  switch (card.type) {
    case 'hold_plan':
      return <HoldPlanCard data={card.data} />
    case 'exits':
      return <ExitsCard data={card.data} />
    case 'close':
      return <CloseCard data={card.data} />
    case 'watch':
      return <WatchCard data={card.data} />
    case 'rule':
      return <RuleCard data={card.data} />
    case 'journal_note':
      return <NoteCard data={card.data} />
  }
}

/** One press sends one change; a failed one can be tried again. */
function useSend<T>(send: () => Promise<T>, fallback: string) {
  const [pending, setPending] = useState(false)
  const [done, setDone] = useState<{ value: T } | null>(null)
  const [error, setError] = useState('')
  const confirm = async () => {
    if (pending) return
    setPending(true)
    setError('')
    try {
      setDone({ value: await send() })
    } catch (err) {
      setError(errorMessage(err, fallback))
    } finally {
      setPending(false)
    }
  }
  return { pending, done, error, confirm }
}

function Shell({ label, title, symbol, badge, children }: { label: string; title: ReactNode; symbol?: string; badge?: ReactNode; children: ReactNode }) {
  return (
    <Card className="overflow-hidden">
      <div className="flex items-start justify-between gap-3 px-4 pt-4 max-sm:flex-col max-sm:gap-2">
        <div className="flex min-w-0 items-center gap-3">
          {symbol && <AssetIcon symbol={symbol} size={38} />}
          <div className="min-w-0">
            <div className="label">{label}</div>
            <div className="font-display text-[19px] leading-snug font-medium text-pretty [overflow-wrap:anywhere] text-text">{title}</div>
          </div>
        </div>
        {badge}
      </div>
      {children}
    </Card>
  )
}

const Rows = ({ children }: { children: ReactNode }) => <dl className="mx-4 mt-4 divide-y divide-border rounded-xl border border-border">{children}</dl>

const Row = ({ label, children, note }: { label: string; children: ReactNode; note?: ReactNode }) => (
  <div className="flex flex-wrap items-baseline gap-x-2.5 gap-y-0.5 px-3.5 py-2.5 text-[13px]">
    <dt className="w-20 shrink-0 text-[12.5px] text-muted sm:w-28">{label}</dt>
    <dd className="min-w-0 flex-1 text-text tabular-nums [overflow-wrap:anywhere]">
      {children}
      {note && <span className="block text-[12px] text-muted">{note}</span>}
    </dd>
  </div>
)

const Change = ({ from, to }: { from: ReactNode; to: ReactNode }) => (
  <>
    <span className="text-muted">{from}</span> → {to}
  </>
)

const Why = ({ text }: { text: string }) => (text ? <p className="px-4 pt-3.5 text-[14px] leading-relaxed text-pretty [overflow-wrap:anywhere] text-text">{text}</p> : null)

function Foot({ hint, button, send, variant = 'primary' }: { hint: string; button: string; send: { pending: boolean; error: string; confirm: () => void }; variant?: 'primary' | 'danger' }) {
  return (
    <div className="flex flex-wrap items-center justify-end gap-x-3 gap-y-2 px-4 pt-4 pb-4">
      <p className="mr-auto text-[12px] text-muted">{hint}</p>
      <Button variant={variant} loading={send.pending} onClick={send.confirm} className="w-full sm:w-auto">
        {button}
      </Button>
      {send.error && (
        <p role="alert" className="flex w-full items-start gap-2 rounded-lg bg-down/8 px-3 py-2 text-[13px] text-down">
          <IconAlert size={15} className="mt-px shrink-0" />
          {send.error}
        </p>
      )}
    </div>
  )
}

function Done({ children, to, link }: { children: ReactNode; to?: string; link?: string }) {
  return (
    <div role="status" className="m-4 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-xl bg-up/8 px-4 py-3">
      <span className="grid size-7 shrink-0 place-items-center rounded-full bg-up/15 text-up">
        <IconCheck size={15} strokeWidth={2.4} />
      </span>
      <span className="min-w-0 flex-1 text-[14px] font-medium text-text max-sm:basis-[70%]">{children}</span>
      {to && (
        <Link to={to} className="inline-flex items-center gap-1 text-[13px] font-medium text-accent-ink hover:underline pointer-coarse:min-h-11">
          {link} <IconArrowRight size={14} />
        </Link>
      )}
    </div>
  )
}

const tradePath = (symbol: string) => `/trade/${encodeURIComponent(symbol)}`

// ── Exits ──

function ExitsCard({ data: d }: { data: ExitsCardData }) {
  const { portfolio, setPortfolio } = usePortfolio()
  const send = useSend(async () => setPortfolio((await sendExits(d)).portfolio), 'The exits could not be set. Please try again.')
  const held = portfolio?.positions.find((p) => p.symbol === d.symbol)
  // After a reload the card reads as set while the position still carries what it asked for.
  const applied = held != null && looks(held) === looks(d.after)
  const rungs = rungsOf({ symbol: d.symbol, qty: d.qty, avgPrice: d.avgPrice, stopLoss: d.after.stopLoss, takeProfit: d.after.takeProfit, exits: d.after.exits ?? undefined }, 0)
  if (!rungs.some((r) => r.key === 'stop')) rungs.unshift({ key: 'stop', label: 'Stop', price: d.after.stopLoss ?? 0, detail: d.after.stopLoss == null ? '' : 'closes everything', pnl: null })
  if (d.after.takeProfit != null && !d.after.exits) rungs.push({ key: 'take', label: 'Take profit', price: d.after.takeProfit, detail: 'closes everything', pnl: null })
  return (
    <Shell label="Exits · paper" symbol={d.symbol} title={`Exits for ${d.symbol} ${d.side} · ${fmtQty(Math.abs(d.qty))} ${d.symbol}`} badge={<Badge tone="accent">Mark {fmtPrice(d.markPrice)}</Badge>}>
      <Rows>
        {rungs.map((r) => (
          <Row key={r.key} label={r.label} note={r.price > 0 ? r.detail : ''}>
            {r.price > 0 ? (
              <>
                {fmtPrice(r.price)} <span className="text-[12px] text-muted">({fmtPct((r.price / d.markPrice - 1) * 100, { sign: true, decimals: 1 })} from mark)</span>
              </>
            ) : (
              <span className="text-down">None: nothing limits the loss</span>
            )}
          </Row>
        ))}
        <Row label="Before">{levelsText(d.current)}</Row>
      </Rows>
      <Why text={d.rationale} />
      {send.done || applied ? (
        <Done to={tradePath(d.symbol)} link="View on Trade">
          Exits set
        </Done>
      ) : (
        <Foot hint="Replaces the exits of your open paper position. Nothing is traded now." button="Set exits" send={send} />
      )}
    </Shell>
  )
}

/** What a position's exits ask for, without what moves with the price. */
const looks = (x: { stopLoss: number | null; takeProfit: number | null; exits?: ExitLevels['exits'] }) =>
  JSON.stringify([
    x.exits?.stopKind === 'trail' ? null : x.stopLoss, x.takeProfit,
    x.exits?.targets.map((t) => [t.price, t.sharePct, !!t.filledAt]) ?? [], x.exits?.breakEven?.done ?? null, x.exits?.trail ? [x.exits.trail.pct, x.exits.trail.atr, x.exits.trail.armPct] : null,
  ])

function levelsText(x: ExitLevels) {
  const plan = x.exits && {
    targets: x.exits.targets.filter((t) => !t.filledAt),
    breakEven: x.exits.breakEven != null && !x.exits.breakEven.done,
    trail: x.exits.trail ? { pct: x.exits.trail.pct, atr: x.exits.trail.atr } : undefined,
  }
  return [x.stopLoss == null ? 'No stop' : `Stop ${fmtPrice(x.stopLoss)}`, x.takeProfit != null && `take profit ${fmtPrice(x.takeProfit)}`, plan && planText(plan)].filter(Boolean).join(' · ')
}

// ── Close ──

function CloseCard({ data: d }: { data: CloseCardData }) {
  const { portfolio, setPortfolio } = usePortfolio()
  const send = useSend(async (): Promise<Trade> => {
    const res: { trade: Trade; portfolio: Portfolio } = await sendClose(d, portfolio)
    setPortfolio(res.portfolio)
    return res.trade
  }, 'The position could not be closed. Please try again.')
  const trade = send.done?.value ?? d.trade
  const all = d.pct >= 100
  return (
    <Shell label="Close · paper" symbol={d.symbol} title={all ? `Close all of ${d.symbol} ${d.side}` : `Close ${Number(d.pct.toFixed(2))}% of ${d.symbol} ${d.side}`} badge={<Badge tone="accent">Mark {fmtPrice(d.markPrice)}</Badge>}>
      <Rows>
        <Row label="Closes" note="At market, so the price can differ a little.">
          {fmtQty((Math.abs(d.qty) * Math.min(d.pct, 100)) / 100)} {d.symbol} · about {fmtUsd(d.value)}
        </Row>
        <Row label="Result">
          <span className={d.pnl >= 0 ? 'text-up' : 'text-down'}>{fmtUsd(d.pnl, { sign: true })}</span> <span className="text-[12px] text-muted">estimate, after closing costs</span>
        </Row>
        <Row label="Left open">{all ? 'Nothing' : `${fmtQty(Math.abs(d.qty) * (1 - d.pct / 100))} ${d.symbol}`}</Row>
      </Rows>
      <Why text={d.rationale} />
      {trade || d.status === 'filled' ? (
        <Done to={tradePath(d.symbol)} link="View on Trade">
          {trade ? `Closed ${fmtQty(trade.qty)} ${d.symbol} at ${fmtPrice(trade.price)}, ${fmtUsd(trade.realizedPnl, { sign: true })}` : 'Closed'}
        </Done>
      ) : (
        <Foot hint="Closes on your paper account only." button={all ? 'Close position' : `Close ${Number(d.pct.toFixed(2))}%`} send={send} />
      )}
    </Shell>
  )
}

// ── Watchlist ──

function WatchCard({ data: d }: { data: WatchCardData }) {
  const send = useSend(
    () => watch.put(d.listId, d.symbol, { ...(d.note != null && { note: d.note }), ...(d.target != null && { target: d.target }) }),
    'The watchlist could not be changed. Please try again.',
  )
  return (
    <Shell label="Watchlist" symbol={d.symbol} title={d.listed ? `Change ${d.symbol} on ${d.listName}` : `Add ${d.symbol} to ${d.listName}`}>
      <Rows>
        <Row label="Market">{d.name}</Row>
        {d.target != null && <Row label="Target">{d.currency === 'USD' ? fmtPrice(d.target) : `${d.target.toLocaleString('en-US')} ${d.currency}`}</Row>}
        {d.note != null && <Row label="Note">{d.note || 'Cleared'}</Row>}
      </Rows>
      {send.done ? (
        <Done to="/today" link="View on Today">
          {d.listed ? 'Changed' : `${d.symbol} is on ${d.listName}`}
        </Done>
      ) : (
        <Foot hint="Only your list changes. Nothing is traded." button={d.listed ? 'Save change' : 'Add to list'} send={send} />
      )}
    </Shell>
  )
}

// ── Rules ──

const ruleText = (r: Rule | null) => (r ? [r.key === 'stopRequired' ? '' : ruleValue(r), r.mode === 'stop' ? 'stop me' : 'remind me'].filter(Boolean).join(' · ') : 'Off')

function RuleCard({ data: d }: { data: RuleCardData }) {
  const send = useSend(() => sendRule(d), 'The rule could not be saved. Please try again.')
  const waiting = send.done?.value.pending.find((p) => p.key === d.key)
  return (
    <Shell label="My rules" title={RULES[d.key]?.name ?? d.key}>
      <Rows>
        <Row label="Rule" note={RULES[d.key]?.about}>
          <Change from={ruleText(d.current)} to={ruleText(d.proposed)} />
        </Row>
        <Row label="Counts from">{d.waitsTo ? `${fmtDate(d.waitsTo, { time: true })}, your next day` : 'As soon as you save it'}</Row>
      </Rows>
      {d.waitsTo && <p className="px-4 pt-3.5 text-[13px] leading-relaxed text-pretty text-muted">This loosens a limit you set for yourself, so it waits until tomorrow. Until then the old rule stands.</p>}
      <Why text={d.rationale} />
      {send.done ? (
        <Done to="/account/rules" link="View my rules">
          {waiting ? `Saved. Counts from ${fmtDate(waiting.at, { time: true })}` : 'Saved. In force now'}
        </Done>
      ) : (
        <Foot hint="Your other rules stay as they are." button="Save rule" send={send} />
      )}
    </Shell>
  )
}

// ── Journal note ──

const named = (list: [string, string][], code: unknown) => list.find(([c]) => c === code)?.[1] ?? 'None'

function NoteCard({ data: d }: { data: NoteCardData }) {
  const send = useSend(() => sendNote(d), 'The note could not be saved. Please try again.')
  const { before, patch } = d
  const kept = before.text?.trim()
  const real = d.account === 'real'
  return (
    <Shell
      label={`Journal note · ${real ? 'real' : 'paper'} trade`}
      symbol={d.symbol}
      title={`${d.symbol} ${d.side} · ${fmtDate(d.openedAt)}`}
      badge={d.pnl == null ? <Badge>Open</Badge> : <Badge tone={d.pnl >= 0 ? 'up' : 'down'}>{fmtUsd(d.pnl, { sign: true })}</Badge>}
    >
      <Rows>
        {d.added && (
          <Row label={kept ? 'Adds' : 'Note'} note={kept && 'Goes under what you wrote before.'}>
            <span className="whitespace-pre-wrap">{d.added}</span>
          </Row>
        )}
        {patch.setup != null && <Row label="Setup"><Change from={before.setup || 'None'} to={patch.setup || 'None'} /></Row>}
        {patch.invalidation != null && <Row label="Wrong if"><Change from={before.invalidation || 'None'} to={patch.invalidation || 'None'} /></Row>}
        {patch.rating != null && <Row label="Decision"><Change from={named(RATINGS, before.rating)} to={named(RATINGS, patch.rating)} /></Row>}
        {patch.feeling != null && <Row label="Feeling"><Change from={named(FEELINGS, before.feeling)} to={named(FEELINGS, patch.feeling)} /></Row>}
        {patch.mistakes != null && (
          <Row label="Mistakes">
            <Change from={before.mistakes?.map((m) => named(MISTAKES, m)).join(', ') || 'None'} to={patch.mistakes.map((m) => named(MISTAKES, m)).join(', ') || 'None'} />
          </Row>
        )}
      </Rows>
      {send.done ? (
        <Done to={`/journal/trades/${encodeURIComponent(d.tradeId)}`} link="View the trade">
          Note saved
        </Done>
      ) : (
        <Foot hint="Only your journal changes." button="Save note" send={send} />
      )}
    </Shell>
  )
}

// ── Holding plan ──

function HoldPlanCard({ data: d }: { data: HoldPlanCardData }) {
  const to = holdPath({
    symbol: d.symbol, side: d.side, days: d.days, money: d.money, leverage: d.leverage, times: d.exposure == null ? null : d.exposure / d.money, mode: d.mode, target: d.target, wrong: d.wrong,
  })
  return (
    <Shell
      label="Can it be held?"
      symbol={d.symbol}
      title={`${d.symbol} ${d.side} · ${d.leverage}× for ${d.days} ${d.days === 1 ? 'day' : 'days'}`}
      badge={<Badge>{d.priceLive ? 'Now' : 'Last close'} {fmtPrice(d.price)}</Badge>}
    >
      <p className="px-4 pt-3.5 text-[14px] leading-relaxed text-pretty text-text">{d.answer}</p>
      {d.known && (
        <Rows>
          <Row label="Liquidated" note={`Range ${fmtShare(d.lowPct)} to ${fmtShare(d.highPct)}, from about ${d.separate.toLocaleString('en-US')} separate holds${d.thin ? '. Too few to trust.' : '.'}`}>
            {fmtShare(d.liquidatedPct)} of past holds
          </Row>
          {d.safeLeverage != null && <Row label="What lasted">Up to {fmtTimes(d.safeLeverage)} got through 95% of them</Row>}
        </Rows>
      )}
      <p className="px-4 pt-3.5 text-[12px] leading-relaxed text-muted">Measured on past prices. It is not a forecast. These buttons open pages; nothing is placed.</p>
      <div className="flex flex-wrap justify-end gap-2 p-4 max-sm:flex-col">
        {d.ticket && (
          <Link to={ticketLink(d.symbol, { side: d.side, size: d.ticket.notional, lev: d.ticket.leverage, stop: d.ticket.stop, take: d.ticket.take })} className={buttonClass('secondary')}>
            Fill in the safer paper ticket
          </Link>
        )}
        <Link to={to} className={buttonClass('primary')}>
          Open the full plan
        </Link>
      </div>
    </Shell>
  )
}
