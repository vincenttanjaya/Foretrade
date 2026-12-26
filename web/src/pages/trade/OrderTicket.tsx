import { useEffect, useEffectEvent, useState, type FormEvent, type ReactNode } from 'react'
import { Link } from 'react-router'
import { useToast } from '../../components/toast'
import { Button } from '../../components/ui/Button'
import { IconAgent, IconX } from '../../components/ui/icons'
import { Input } from '../../components/ui/Input'
import { Skeleton } from '../../components/ui/Spinner'
import { Tabs } from '../../components/ui/Tabs'
import { api } from '../../lib/api'
import { useAssets } from '../../lib/assets'
import { alertsChanged } from '../../lib/chartnotes'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { exitsApi } from '../../lib/exits'
import { fmtPct, fmtPrice, fmtQty, fmtUsd } from '../../lib/format'
import { maxOrder, previewOrder, usePerpRules } from '../../lib/perp'
import { usePortfolio } from '../../lib/portfolio'
import { alreadySent, useRetryId } from '../../lib/retryId'
import { riskPath } from '../../lib/risk'
import type { AlertRequest, Side } from '../../lib/types'
import { RiskBlock } from '../plan/RiskBlock'
import { openGate } from '../plan/RuleCheck'
import { feedPriceState } from '../strategies/quoteFeeds'
import { isStockPerp } from '../strategies/strategy'
import { HoldCheck } from '../hold/HoldCheck'
import { HoldNote } from '../hold/HoldNote'
import type { TicketDraft } from './chart/levels'
import { useTicketExits } from './ExitsFields'
import { useHowSure } from './HowSure'
import { useExpiry, usePair } from './LimitTerms'
import { OpenOrders } from './OpenOrders'
import { OrderCost } from './OrderCost'
import { LeverageSlider, NoPerp, PerpNotes, PerpSummary } from './PerpTicket'
import { ReducePosition } from './PositionExits'
import { StagedEntry } from './StagedEntry'
import { checkTicket, FEE_RATE, MAX_FILL, MIN_NOTIONAL, resultingQty, roundPrice } from './util'

/**
 * Ticket fields as typed (strings), so the Copilot and the chart can pre-fill them. `limit` is a Copilot plan's entry or
 * a price chosen on the chart ('' = whatever the order type says).
 * `leverage` (market orders only) makes `amount` the margin: the order's notional is margin × leverage. An account on
 * perp exchange rules has real leverage instead (`perpLev` below), and there `amount` is always the notional.
 */
export type Ticket = {
  side: Side
  amount: string
  stop: string
  take: string
  source: 'manual' | 'copilot' | 'hold' // hold: a holding plan's link (lib/hold.ts)
  note: string
  limit: string
  leverage: number
  perpLeverage?: number // perp rules: the leverage a holding plan asks for, until the user picks one
}
export const blankTicket = (side: Side = 'buy'): Ticket => ({ side, amount: '', stop: '', take: '', source: 'manual', note: '', limit: '', leverage: 1 })

// ponytail: leverage lives on the ticket; positions don't store it (the Account shows the stop, not the leverage). Store positions.leverage and accrue funding from the Hyperliquid rate when margin accounting matters
export const LEVERAGES = [1, 2, 3, 5, 10]

/** Est. liquidation of simulated isolated margin opened at `price` (0.5% maintenance), rounded like a chart level. */
export const liquidation = (side: Side, price: number, leverage: number) =>
  roundPrice(price * (side === 'buy' ? 1 - 1 / leverage + 0.005 : 1 + 1 / leverage - 0.005))

/** Perp rules: a new position's leverage until the user picks one, the lowest cap of any symbol. */
const DEFAULT_PERP_LEVERAGE = 5

const optionalNum = (s: string) => (s.trim() ? Number(s) : null)
const round2 = (x: number) => Math.round(x * 100) / 100
const usd = (x: number) => fmtUsd(x, { decimals: Number.isInteger(x) ? 0 : 2 })

function positionText(qty: number, symbol: string) {
  return Math.abs(qty) < 1e-9 ? 'Flat' : `${fmtQty(Math.abs(qty))} ${symbol} ${qty > 0 ? 'long' : 'short'}`
}

/** Paper market order in USD with optional stop / target, or a limit / stop-entry order (a buy/sell price alert). */
export function OrderTicket({
  symbol,
  price,
  ticket,
  onChange,
  onFilled,
  waiting,
  onDraft,
}: {
  symbol: string
  price: number | undefined // live price; undefined until known
  ticket: Ticket
  onChange: (t: Ticket) => void
  onFilled: () => void
  waiting?: string // what the price line says until the first price, e.g. a listed stock's first Yahoo quote
  onDraft?: (d: TicketDraft) => void // the order as it stands, for the chart's lines
}) {
  const { portfolio, setPortfolio, refresh } = usePortfolio()
  const asset = useAssets().bySymbol[symbol]
  const quote = asset?.quoteFeed // a quote feed outside its session fills at the last close; an unknown state, at the last quote
  // Crypto and perps quote live; a quote feed's open-session price says how fresh it is from its own source and delay
  // ("real-time · 04:20:15 UTC", "about 2 min behind · 04:18 UTC", "delayed · last trade 01:12 UTC"), never "live".
  const priceState = !quote ? 'live' : feedPriceState(quote)
  const livePrice = quote ? 'latest price' : 'live price'
  const { toast } = useToast()
  const [busy, setBusy] = useState(false)
  const retry = useRetryId()
  const [mode, setMode] = useState<'market' | 'limit' | 'steps'>('market')
  const [trigger, setTrigger] = useState<string | null>(null) // null = the default: last price −1% for a buy, +1% for a sell
  const [picked, setPicked] = useState<number | null>(null) // perp rules: null = the position's leverage, else the default
  const [placed, setPlaced] = useState(0) // bumps OpenOrders after a limit order
  const [gate, setGate] = useState(openGate) // what the user's own rules say about the order (RiskBlock)
  const set = (patch: Partial<Ticket>) => onChange({ ...ticket, ...patch })
  useEffect(() => {
    if (ticket.source === 'manual' && !ticket.limit) return
    // "Use this plan" is a market order; "Place limit at …" a limit order at the plan's entry.
    setMode(ticket.limit ? 'limit' : 'market')
    if (ticket.limit) setTrigger(ticket.limit)
  }, [ticket.source, ticket.limit])

  const px = price ?? 0
  const limit = mode === 'limit'
  const triggerText = trigger ?? (px > 0 ? String(roundPrice(px * (ticket.side === 'buy' ? 0.99 : 1.01))) : '')
  const trig = Number(triggerText)
  const op = trig < px ? 'below' : 'above' // a trigger under the mark waits for a dip, over it for a breakout
  const triggerError = limit && px > 0 && !(trig > 0 && trig !== px) ? `Set a trigger price above or below the ${livePrice}.` : undefined
  const fillPx = limit ? (trig > 0 ? trig : 0) : px // the price the order is sized and checked at
  const held = portfolio?.positions.find((p) => p.symbol === symbol)
  const posQty = held?.qty ?? 0
  const bp = portfolio?.buyingPower ?? 0
  const perp = portfolio?.mode === 'perp'
  const rules = usePerpRules(perp)
  const terms = rules?.symbols[symbol]
  const perpLev = Math.min(picked ?? ticket.perpLeverage ?? held?.perp?.leverage ?? DEFAULT_PERP_LEVERAGE, terms?.maxLeverage ?? DEFAULT_PERP_LEVERAGE)
  const lev = limit || perp ? 1 : ticket.leverage // limit orders stay 1×
  const margin = parseFloat(ticket.amount)
  const amount = lev > 1 ? round2(margin * lev) : margin // the order's notional
  // An order that only trims or closes the position leaves nothing on its side to liquidate (or to stop there).
  const dir = ticket.side === 'buy' ? 1 : -1
  const trims = posQty * dir < 0 && resultingQty(posQty, ticket.side, amount > 0 ? amount : 0, fillPx) * dir <= 0
  const liq = lev > 1 && fillPx > 0 && !trims ? liquidation(ticket.side, fillPx, lev) : null
  const stop = optionalNum(ticket.stop)
  const take = optionalNum(ticket.take)
  // Empty, or past the liquidation price: the order's stop goes at the est. liquidation. An empty stop on a same-side add
  // sends none when the position already holds a tighter one, so the engine keeps it.
  const kept = stop == null && posQty * dir > 0 ? (held?.stopLoss ?? null) : null
  const keeps = liq != null && kept != null && (ticket.side === 'buy' ? kept >= liq : kept <= liq)
  const stopAtLiq = liq != null && !keeps && (stop == null || (ticket.side === 'buy' ? stop < liq : stop > liq))
  // A limit order's buying power is checked when it fills, so the ticket doesn't cap it.
  const errors = checkTicket({ side: ticket.side, amount, price: fillPx, posQty, buyingPower: limit || perp ? Infinity : bp, stop, take, leverage: lev })
  const order = { symbol, side: ticket.side, price: fillPx, leverage: perpLev }
  const preview = perp && rules ? previewOrder(portfolio, rules, { ...order, notional: amount }) : null
  const perpMax = perp && rules ? maxOrder(portfolio, rules, order) : 0
  if (!limit && !errors.amount && preview && !preview.fits)
    errors.amount = `Not enough margin. The most you can ${ticket.side} at ${perpLev}× is about ${fmtUsd(perpMax * MAX_FILL)}.`
  // On perp rules nothing is moved for the user: a stop the liquidation would beat is only pointed out.
  const perpLiq = preview && preview.qty * dir > 0 ? preview.liquidationPrice : null
  const stopTooFar = perpLiq != null && stop != null && !errors.stop && (dir > 0 ? stop <= perpLiq : stop >= perpLiq)
  const draft: TicketDraft = { side: ticket.side, entry: limit && trig > 0 ? trig : null, stop, take, notional: amount > 0 ? amount : 0, leverage: perp ? perpLev : lev, liquidation: perpLiq ?? liq }
  const report = useEffectEvent(() => onDraft?.(draft))
  useEffect(() => report(), [JSON.stringify(draft)]) // eslint-disable-line react-hooks/exhaustive-deps -- keyed on its values
  // What the exits hang on: the position after the order at its new average. A resting order knows only its own price.
  const after = resultingQty(posQty, ticket.side, amount > 0 ? amount : 0, fillPx)
  const adds = !limit && held != null && posQty * dir > 0 && after !== 0
  const pair = usePair({ side: ticket.side, price: px, first: trig, posQty })
  const second = limit ? pair.order : null
  const exits = useTicketExits({
    symbol,
    side: ticket.side,
    price: fillPx,
    after,
    entry: adds ? (posQty * held.avgPrice + (after - posQty) * fillPx) / after : !limit && held && after * posQty > 0 ? held.avgPrice : fillPx,
    stop: (stopAtLiq ? liq : stop) ?? (limit || after * posQty <= 0 ? null : (held?.stopLoss ?? null)),
    ...(second && { pair: { price: second.price!, stop: second.stopLoss ?? null } }),
  })
  const expiry = useExpiry()
  const sure = useHowSure(`${symbol} ${ticket.side}`)
  const opens = posQty === 0 || after * posQty < 0 // only the order that opens a position is asked about
  const sureOf = opens ? sure.pct : undefined
  const ready = portfolio != null && (!perp || terms != null) && px > 0 && Object.keys(errors).length === 0 && !triggerError && !exits.error && !(limit && (expiry.error || pair.error))
  const amountError = ticket.amount !== '' ? errors.amount : undefined
  const qty = fillPx > 0 && amount > 0 ? amount / fillPx : NaN

  const room = perp ? perpMax : bp // what the chips take a share of
  const chip = (pct: number) => String(Math.floor(((room * (pct / 100) * (pct === 100 ? MAX_FILL : 1)) / lev) * 100) / 100)

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!ready || busy || gate.blocked) return
    setBusy(true)
    const proposalId = retry.next(`${mode} ${ticket.side} ${symbol}`)
    const done = () => {
      retry.answered()
      exits.reset()
      expiry.reset()
      pair.reset()
      sure.reset()
      onChange(limit ? blankTicket(ticket.side) : { ...blankTicket(ticket.side), leverage: ticket.leverage })
      if (!limit) return onFilled()
      setTrigger(null)
      setPlaced((n) => n + 1)
    }
    try {
      if (limit) {
        const first: AlertRequest = {
          symbol,
          op,
          price: trig,
          action: ticket.side,
          notional: Math.round(amount * 100) / 100,
          stopLoss: stop ?? undefined,
          takeProfit: take ?? undefined,
          note: ticket.note || undefined,
          leverage: perp ? perpLev : undefined,
          source: 'ticket',
          proposalId,
          exits: exits.plan,
          expiresAt: expiry.expiresAt(),
          sure: sureOf,
        }
        if (second) await exitsApi.pair([first, { ...first, proposalId: undefined, ...second }]) // both or neither, so the first one's id covers both
        else await api.createAlert(first)
        toast(second ? 'Both orders placed. The first to fill cancels the other.' : `Limit ${ticket.side} placed`)
        alertsChanged()
        done()
        return
      }
      const { trade, portfolio: next } = await api.placeOrder({
        symbol,
        side: ticket.side,
        notional: round2(amount),
        stopLoss: (stopAtLiq ? liq : stop) ?? undefined,
        takeProfit: take ?? undefined,
        source: ticket.source === 'copilot' ? 'copilot' : 'manual',
        proposalId,
        leverage: perp ? perpLev : undefined,
        exits: exits.plan,
        note: ticket.note || (lev > 1 ? `${lev}× leverage (paper)` : undefined),
        accept: gate.accept,
        sure: sureOf,
      })
      setPortfolio(next)
      const levText = lev > 1 ? ` · ${lev}×${stopAtLiq ? ` · stop at liquidation ${fmtPrice(liq)}` : ''}` : ''
      toast(`${trade.side === 'buy' ? 'Bought' : 'Sold'} ${fmtQty(trade.qty)} ${symbol} at ${fmtPrice(trade.price)}${levText} (paper).`)
      done()
    } catch (err) {
      if (alreadySent(err)) {
        toast('Your first try did go through, so the order was not sent twice.')
        done()
      } else {
        retry.answered(err)
        toast(errorMessage(err, 'The order did not go through. Please try again.'), 'error')
      }
      void refresh() // buying power may have moved since the last poll
    } finally {
      setBusy(false)
    }
  }

  const tabs = (
    <Tabs
      aria-label="Order type"
      size="sm"
      value={mode}
      onChange={setMode}
      items={[
        { value: 'market', label: 'Market' },
        { value: 'limit', label: 'Limit' },
        { value: 'steps', label: 'Steps' },
      ]}
    />
  )
  if (mode === 'steps')
    return (
      <>
        <StagedEntry
          symbol={symbol}
          price={px}
          tabs={tabs}
          side={ticket.side}
          onSide={(side) => set({ side })}
          leverage={perpLev}
          onLeverage={setPicked}
          terms={perp ? terms : undefined}
          onPlaced={() => (setPlaced((n) => n + 1), onFilled())}
        />
        {perp && rules && !terms && (
          <div className="px-4 pb-4">
            <NoPerp symbol={symbol} />
          </div>
        )}
        <OpenOrders symbol={symbol} version={placed} />
      </>
    )
  return (
    <>
      <form onSubmit={submit} noValidate className="space-y-4 p-4">
        {ticket.source === 'copilot' && (
          <div className="flex items-center gap-2 rounded-lg bg-accent-soft py-1.5 pr-1.5 pl-3 text-[12.5px] text-accent-ink">
            <IconAgent size={14} />
            Pre-filled from the Copilot plan
            <button
              type="button"
              onClick={() => set({ source: 'manual', note: '', limit: '' })} // a trigger already shown stays as it is
              aria-label="Treat as a manual order"
              title="Treat as a manual order"
              className="ml-auto grid size-6 place-items-center rounded-md transition-colors hover:bg-accent/15"
            >
              <IconX size={13} />
            </button>
          </div>
        )}

        {ticket.source === 'hold' && <HoldNote stop={ticket.stop !== ''} onClose={() => set({ source: 'manual', note: '', limit: '' })} />}

        {tabs}

        <div role="group" aria-label="Side" className="grid grid-cols-2 gap-1 rounded-lg border border-border bg-surface-2 p-1">
          {(['buy', 'sell'] as const).map((s) => {
            const active = ticket.side === s
            return (
              <button
                key={s}
                type="button"
                aria-pressed={active}
                onClick={() => set({ side: s })}
                className={cx(
                  'inline-flex h-9 items-center justify-center gap-1.5 rounded-md text-sm font-medium transition-colors pointer-coarse:h-11',
                  active ? 'bg-surface text-text shadow-[0_1px_2px_rgb(0_0_0/0.08)]' : 'text-muted hover:text-text',
                )}
              >
                <span aria-hidden="true" className={cx('text-[0.75em]', s === 'buy' ? 'text-up' : 'text-down', !active && 'opacity-50')}>
                  {s === 'buy' ? '▲' : '▼'}
                </span>
                {s === 'buy' ? 'Buy' : 'Sell'}
              </button>
            )
          })}
        </div>

        {perp && terms && <LeverageSlider value={perpLev} terms={terms} onChange={setPicked} />}
        {!limit && !perp && (
          <div className="flex items-center justify-between gap-3">
            <span className="label">Leverage</span>
            <Tabs
              aria-label="Leverage"
              size="sm"
              value={String(ticket.leverage)}
              onChange={(v) => set({ leverage: Number(v) })}
              items={LEVERAGES.map((l) => ({ value: String(l), label: `${l}×` }))}
            />
          </div>
        )}

        <div>
          <div className="mb-1.5 flex items-baseline justify-between gap-2">
            <label htmlFor="ticket-amount" className="label">
              {lev > 1 ? 'Margin (USD)' : perp ? 'Order size (USD)' : 'Amount (USD)'}
            </label>
            <span className="flex items-center gap-1.5 text-[11.5px] text-muted">
              {perp ? 'Free margin' : 'Buying power'}
              {portfolio ? <span className="font-mono text-text tabular-nums">{fmtUsd(portfolio.perp?.freeMargin ?? bp)}</span> : <Skeleton className="h-3 w-16" />}
            </span>
          </div>
          <div className="relative">
            <span aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 font-mono text-sm text-muted">
              $
            </span>
            <Input
              id="ticket-amount"
              type="number"
              inputMode="decimal"
              min={MIN_NOTIONAL}
              step="any"
              placeholder="0.00"
              value={ticket.amount}
              onChange={(e) => set({ amount: e.target.value })}
              aria-invalid={amountError ? true : undefined}
              aria-describedby="ticket-amount-hint"
              className="h-11 pl-7 font-mono text-[15px] tabular-nums"
            />
          </div>
          <div className="mt-2 grid grid-cols-3 gap-2">
            {[25, 50, 100].map((p) => (
              <button
                key={p}
                type="button"
                disabled={!portfolio || room < MIN_NOTIONAL}
                onClick={() => set({ amount: chip(p) })}
                className="h-7 pointer-coarse:h-11 rounded-md border border-border font-mono text-[11.5px] text-muted transition-colors hover:border-muted/50 hover:bg-surface-2 hover:text-text disabled:pointer-events-none disabled:opacity-45"
              >
                {p === 100 ? 'Max' : `${p}%`}
              </button>
            ))}
          </div>
          <p id="ticket-amount-hint" className={cx('mt-1.5 min-h-[18px] text-[12px]', amountError ? 'text-down' : 'text-muted')}>
            {amountError ?? (px > 0 ? `${symbol} at ${fmtPrice(px)} · ${priceState}` : (waiting ?? 'Waiting for a price…'))}
          </p>
        </div>

        {limit && (
          <div>
            <label htmlFor="ticket-trigger" className="label mb-1.5 block">
              Trigger price
            </label>
            <Input
              id="ticket-trigger"
              type="number"
              inputMode="decimal"
              min={0}
              step="any"
              value={triggerText}
              onChange={(e) => setTrigger(e.target.value)}
              aria-invalid={triggerError ? true : undefined}
              aria-describedby="ticket-trigger-hint"
              className="font-mono tabular-nums"
            />
            <p id="ticket-trigger-hint" className={cx('mt-1.5 text-[12px]', triggerError ? 'text-down' : 'text-muted')}>
              {triggerError ?? (trig > 0 && px > 0 ? `${fmtPct((trig / px - 1) * 100, { sign: true })} from the ${quote ? 'latest' : 'live'} ${fmtPrice(px)}` : '')}
            </p>
          </div>
        )}

        {limit && pair.field}
        {limit && expiry.field}

        <div className="grid grid-cols-2 gap-3">
          <LevelInput id="ticket-stop" label="Stop loss" value={ticket.stop} error={errors.stop} onChange={(v) => set({ stop: v })} />
          <LevelInput id="ticket-take" label="Take profit" value={ticket.take} error={errors.take} onChange={(v) => set({ take: v })} />
        </div>
        {stopTooFar && (
          <p className="-mt-2 text-[12px] text-down">
            This stop is past {fmtPrice(perpLiq)}, where the account is liquidated, so it would never fill.
          </p>
        )}
        {liq != null && <p className="-mt-2 text-[12px] text-muted">Empty or past liquidation → the stop is set at the est. liquidation (a tighter stop you already hold is kept).</p>}

        {exits.field}

        <dl className="space-y-1.5 rounded-lg bg-surface-2 px-3 py-2.5 text-[12.5px]">
          {lev > 1 && <Row label="Position size">{margin > 0 ? `${usd(amount)} (margin ${usd(margin)} × ${lev}×)` : '—'}</Row>}
          {liq != null && (
            <Row label="Est. liquidation">
              {fmtPrice(liq)} ({fmtPct((liq / fillPx - 1) * 100, { sign: true, decimals: 1 })})
            </Row>
          )}
          <Row label="Est. quantity">{Number.isFinite(qty) ? `${fmtQty(qty)} ${symbol}` : '—'}</Row>
          {perp ? (
            <PerpSummary symbol={symbol} price={fillPx} portfolio={portfolio} preview={preview} row={Row} />
          ) : (
            <Row label="Est. fee (0.1%)">{amount > 0 ? fmtUsd(amount * FEE_RATE) : '—'}</Row>
          )}
          {posQty !== 0 && <Row label="Position now">{positionText(posQty, symbol)}</Row>}
          <Row label="Position after">
            {amount > 0 && fillPx > 0 ? positionText(resultingQty(posQty, ticket.side, amount, fillPx), symbol) : '—'}
          </Row>
        </dl>

        {amount > 0 && !trims && (perp ? terms != null && perpLev > 1 : lev > 1) && <HoldCheck symbol={symbol} side={dir > 0 ? 'long' : 'short'} leverage={perp ? perpLev : lev} size={amount} />}
        {amount > 0 && mode === 'market' && (perp ? terms != null : isStockPerp(symbol, asset?.venue)) && (
          <OrderCost symbol={symbol} side={ticket.side} notional={amount} leverage={perp ? perpLev : lev} leaving={trims} />
        )}
        {amount >= 1 && !trims && (!perp || terms != null) && (
          <Link
            to={riskPath({ book: 'paper', symbol, side: dir > 0 ? 'long' : 'short', size: Math.round(amount * 100) / 100, leverage: perp ? perpLev : lev })}
            className="-my-2 inline-flex min-h-11 items-center self-start text-[13px] font-medium text-accent-ink hover:underline"
          >
            What does this do to my risk?
          </Link>
        )}
        <RiskBlock
          key={symbol}
          symbol={symbol}
          side={ticket.side}
          notional={amount}
          stop={stopAtLiq ? liq : exits.levels.stop}
          take={take ?? exits.levels.take}
          price={limit ? fillPx : undefined}
          leverage={perp ? perpLev : undefined}
          onNotional={(usd) => set({ amount: String(Math.floor((usd / lev) * 100) / 100) })}
          onStop={(v) => set({ stop: String(v) })}
          onGate={setGate}
        />

        {perp && rules && (terms ? <PerpNotes rules={rules} terms={terms} leverage={perpLev} /> : <NoPerp symbol={symbol} />)}

        {opens && sure.field}

        <div>
          <Button type="submit" size="lg" className="w-full" loading={busy} disabled={!ready || gate.blocked}>
            {limit
              ? second
                ? `Place both orders · ${fmtUsd(amount, { decimals: 0 })} each`
                : `Place limit ${ticket.side}${amount > 0 && trig > 0 ? ` · ${fmtUsd(amount, { decimals: 0 })} at ${fmtPrice(trig)}` : ''}`
              : `Confirm ${ticket.side} (paper)`}
          </Button>
          <p className="mt-2 text-center text-[11.5px] leading-snug text-muted">
            {limit && trig > 0
              ? `Fills at market (± 2 bps) once ${symbol} trades at or ${op} ${fmtPrice(trig)}, checked every 15 s. ${perp ? 'Margin' : 'Buying power'} is checked when it fills.`
              : liq != null
                ? 'Simulated leverage: the est. liquidation (0.5% maintenance) is an ordinary stop, checked every 15 s, so a gap can fill past it. No funding accrues. Paper only.'
                : 'Simulated market order at the latest price ± 2 bps. Nothing reaches a real venue.'}
          </p>
        </div>
      </form>
      {held && <ReducePosition position={held} onClosed={onFilled} />}
      <OpenOrders symbol={symbol} version={placed} />
    </>
  )
}

function LevelInput({
  id,
  label,
  value,
  error,
  onChange,
}: {
  id: string
  label: string
  value: string
  error?: string
  onChange: (v: string) => void
}) {
  return (
    <div className="min-w-0">
      <label htmlFor={id} className="label mb-1.5 block">
        {label}
      </label>
      <Input
        id={id}
        type="number"
        inputMode="decimal"
        min={0}
        step="any"
        placeholder="Optional"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? `${id}-error` : undefined}
        className="font-mono tabular-nums"
      />
      {error && (
        <p id={`${id}-error`} className="mt-1 text-[11.5px] leading-snug text-down">
          {error}
        </p>
      )}
    </div>
  )
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex items-baseline justify-between gap-3">
      <dt className="text-muted">{label}</dt>
      <dd className="truncate font-mono text-text tabular-nums">{children}</dd>
    </div>
  )
}
