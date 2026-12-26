// Under a position's row: its exits as a readable ladder, and "Manage" with a partial close and the exits form.
// ClosePart is also under the ticket. Everything is reduce-only: the API never closes more than is held.
import { useId, useState } from 'react'
import { useToast } from '../../components/toast'
import { Button } from '../../components/ui/Button'
import { IconCheck, IconChevron } from '../../components/ui/icons'
import { Input } from '../../components/ui/Input'
import { PriceChange } from '../../components/ui/PriceChange'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { away, draftOf, exitsApi, level, pnlAt, readExits, rungsOf, type ExitContext } from '../../lib/exits'
import { fmtPrice, fmtQty, fmtUsd } from '../../lib/format'
import { usePortfolio } from '../../lib/portfolio'
import { alreadySent, useRetryId } from '../../lib/retryId'
import type { Position } from '../../lib/types'
import { SaveReason } from '../ideas/reasons/SaveReason'
import { Affix, ExitsFields, useFeeRate } from './ExitsFields'

/** One table row across every column; its content keeps to the visible width of the scrolling table (its `@container`). */
export function PositionExitsRow({ position, cols, onChanged }: { position: Position; cols: number; onChanged?: () => void }) {
  return (
    <tr>
      <td colSpan={cols} className="p-0">
        <div className="sticky left-0 w-[100cqw] px-4 pb-3 whitespace-normal">
          <PositionExits position={position} onChanged={onChanged} />
        </div>
      </td>
    </tr>
  )
}

/** The ladder and "Manage" of one position: under its table row, or on its phone card. */
export function PositionExits({ position: p, onChanged }: { position: Position; onChanged?: () => void }) {
  const [open, setOpen] = useState(false)
  const id = useId()
  const rungs = rungsOf(p, useFeeRate(p.symbol))
  return (
    <div className="rounded-lg border border-border">
      {rungs.length > 0 && (
        <ul aria-label={`${p.symbol} exits`} className="divide-y divide-border border-b border-border">
          {rungs.map((r) => (
            <li key={r.key} className="grid grid-cols-[minmax(0,1fr)_auto_auto] items-baseline gap-x-3 px-3 py-1.5 text-[12.5px] sm:grid-cols-[140px_minmax(0,1fr)_auto_92px]">
              <span className={cx('flex items-center gap-1 font-medium', r.filled ? 'text-muted' : 'text-text')}>
                {r.label}
                {r.filled && <IconCheck size={13} strokeWidth={2.4} className="text-up" />}
              </span>
              <span className="order-last col-span-3 text-[12px] text-muted sm:order-none sm:col-span-1">{r.detail}</span>
              <span className="text-right font-mono text-text tabular-nums">
                {fmtPrice(r.price)}
                {!r.filled && <span className="ml-1.5 text-[11.5px] text-muted">{away(r.price, p.markPrice)}</span>}
              </span>
              <span className="min-w-16 text-right">{r.pnl != null && <PriceChange value={r.pnl} kind="usd" className="text-[12.5px]" />}</span>
            </li>
          ))}
        </ul>
      )}
      <button
        type="button"
        aria-expanded={open}
        aria-controls={id}
        aria-label={`Manage ${p.symbol} position`}
        onClick={() => setOpen(!open)}
        className="flex min-h-11 w-full items-center justify-between gap-3 rounded-lg px-3 text-left text-[12.5px] transition-colors hover:bg-surface-2"
      >
        <span className="text-muted">
          {rungs.length ? 'P&L at each level is an estimate, with the fee and slippage.' : p.stopLoss == null ? (p.perp ? 'No stop set. Only you, or the liquidation, would close this.' : 'No stop set. Nothing closes this but you.') : 'No targets or trailing stop.'}
        </span>
        <span className="flex shrink-0 items-center gap-1.5 font-medium text-text">
          Manage
          <IconChevron size={14} className={cx('text-muted transition-transform duration-150', open ? '-rotate-90' : 'rotate-90')} />
        </span>
      </button>
      {open && (
        // A fill in the meantime changes what the shares mean, so the forms start again from the new size.
        <div id={id} key={p.qty} className="grid gap-6 border-t border-border p-3 @3xl:grid-cols-2">
          <ClosePart position={p} onClosed={onChanged} />
          <ExitsEditor position={p} />
          <div className="@3xl:col-span-2">
            <SaveReason symbol={p.symbol} side={p.qty > 0 ? 'long' : 'short'} origin="paper" size="sm" className="min-h-11" />
          </div>
        </div>
      )}
    </div>
  )
}

/** Under the ticket while the symbol is held: ClosePart behind one line. */
export function ReducePosition({ position: p, onClosed }: { position: Position; onClosed: () => void }) {
  const [open, setOpen] = useState(false)
  const id = useId()
  return (
    <div className="border-t border-border">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen(!open)}
        className="flex min-h-11 w-full items-center justify-between gap-3 px-4 text-left text-[13px] transition-colors hover:bg-surface-2"
      >
        <span className="font-medium text-text">Close part</span>
        <span className="flex min-w-0 items-center gap-2 text-[12px] text-muted">
          <span className="truncate">
            {fmtQty(Math.abs(p.qty))} {p.symbol} {p.qty > 0 ? 'long' : 'short'}
          </span>
          <IconChevron size={14} className={cx('shrink-0 transition-transform duration-150', open ? '-rotate-90' : 'rotate-90')} />
        </span>
      </button>
      {open && (
        <div id={id} key={p.qty} className="px-4 pt-1 pb-4">
          <ClosePart position={p} onClosed={onClosed} />
        </div>
      )}
    </div>
  )
}

/** Closes 25/50/75/100% or an exact size at market. Picking a share sends nothing; the button under it does. */
export function ClosePart({ position: p, onClosed }: { position: Position; onClosed?: () => void }) {
  const { setPortfolio, refresh } = usePortfolio()
  const { toast } = useToast()
  const retry = useRetryId()
  const feeRate = useFeeRate(p.symbol)
  const id = useId()
  const [pct, setPct] = useState<number | null>(null)
  const [size, setSize] = useState('')
  const [busy, setBusy] = useState(false)
  const held = Math.abs(p.qty)
  const exact = size.trim() !== ''
  const qty = exact ? Number(size) : pct ? (held * pct) / 100 : 0
  const error = exact && !(qty > 0) ? 'Enter a size above zero.' : qty > held * (1 + 1e-9) ? `You hold ${fmtQty(held)} ${p.symbol}. This only closes, it never flips.` : ''
  const ready = qty > 0 && !error
  const pnl = pnlAt(Math.sign(p.qty), qty, p.avgPrice, p.markPrice, feeRate)
  const what = exact ? `${fmtQty(qty)} ${p.symbol}` : pct === 100 ? 'all' : `${pct}%`

  async function close() {
    setBusy(true)
    const share = exact ? { qty } : { pct: pct! }
    try {
      const { trade, portfolio } = await exitsApi.closePart({ symbol: p.symbol, ...share, proposalId: retry.next(`close ${p.symbol} ${JSON.stringify(share)}`) })
      retry.answered()
      setPortfolio(portfolio)
      toast(`Closed ${fmtQty(trade.qty)} ${p.symbol} at ${fmtPrice(trade.price)}, realized ${fmtUsd(trade.realizedPnl, { sign: true })} (paper).`)
      onClosed?.()
    } catch (err) {
      if (alreadySent(err)) {
        retry.answered()
        toast('Your first try did go through, so it was not closed twice.')
        onClosed?.()
      } else {
        retry.answered(err)
        toast(errorMessage(err, `Could not close ${p.symbol}. Please try again.`), 'error')
      }
      void refresh() // e.g. a stop closed it first
    } finally {
      setBusy(false)
    }
  }

  return (
    <section aria-label={`Close part of ${p.symbol}`}>
      <h3 className="label mb-1.5">Close now</h3>
      <div role="group" aria-label="Share to close" className="grid grid-cols-4 gap-2">
        {[25, 50, 75, 100].map((n) => (
          <button
            key={n}
            type="button"
            aria-pressed={!exact && pct === n}
            onClick={() => (setPct(n), setSize(''))}
            className={cx(
              'h-11 rounded-lg border font-mono text-[12.5px] transition-colors sm:h-9',
              !exact && pct === n ? 'border-accent bg-accent-soft text-accent-ink' : 'border-border text-muted hover:border-muted/50 hover:bg-surface-2 hover:text-text',
            )}
          >
            {n === 100 ? 'All' : `${n}%`}
          </button>
        ))}
      </div>
      <label htmlFor={id} className="mt-3 mb-1 block text-[12px] text-muted">
        Or an exact size
      </label>
      <span className="relative block">
        <Input
          id={id}
          type="number"
          inputMode="decimal"
          min={0}
          step="any"
          placeholder={fmtQty(held)}
          value={size}
          onChange={(e) => setSize(e.target.value)}
          aria-invalid={!!error || undefined}
          aria-describedby={`${id}-hint`}
          className="h-11 pr-16 font-mono tabular-nums sm:h-10"
        />
        <Affix className="right-3">{p.symbol}</Affix>
      </span>
      <p id={`${id}-hint`} className={cx('mt-1.5 min-h-[18px] text-[12px] leading-snug', error ? 'text-down' : 'text-muted')}>
        {error || (ready ? `${fmtQty(qty)} ${p.symbol}, about ${fmtUsd(qty * p.markPrice)}. Realizes est. ${fmtUsd(pnl, { sign: true })} after the fee.` : 'Pick a share. What stays open keeps its stop and targets.')}
      </p>
      <Button className="mt-2 h-11 w-full" variant="secondary" loading={busy} disabled={!ready} onClick={() => void close()}>
        {ready ? `Close ${what} at market (paper)` : 'Close at market (paper)'}
      </Button>
    </section>
  )
}

function ExitsEditor({ position: p }: { position: Position }) {
  const { setPortfolio, refresh } = usePortfolio()
  const { toast } = useToast()
  const id = useId()
  const was = p.stopLoss == null ? '' : String(level(p.stopLoss))
  const [draft, setDraft] = useState(() => draftOf(p.exits))
  const [typed, setTyped] = useState<string | null>(null) // null = the stop as it is, which a trail may still be moving
  const [busy, setBusy] = useState(false)
  const [refused, setRefused] = useState('')
  const stopText = typed ?? was
  const stop = stopText.trim() === '' ? null : Number(stopText)
  const dir = p.qty > 0 ? 1 : -1
  const context: ExitContext = { dir, price: p.markPrice, entry: p.avgPrice, stop, qty: Math.abs(p.qty), feeRate: useFeeRate(p.symbol) }
  const read = readExits(draft, context)
  const stopError = typed != null && stop != null && !(stop > 0 && dir * (p.markPrice - stop) > 0) ? `Set this ${dir > 0 ? 'below' : 'above'} ${fmtPrice(p.markPrice)}.` : ''

  async function save() {
    setBusy(true)
    setRefused('')
    try {
      const { portfolio } = await exitsApi.set(p.symbol, { ...read.plan, ...(typed != null && typed !== was && { stopLoss: stop }), expectQty: p.qty })
      setPortfolio(portfolio)
      setTyped(null)
      setDraft(draftOf(portfolio.positions.find((x) => x.symbol === p.symbol)?.exits))
      toast(`${p.symbol} exits saved (paper).`)
    } catch (err) {
      setRefused(errorMessage(err, 'Could not save the exits. Please try again.'))
      void refresh()
    } finally {
      setBusy(false)
    }
  }

  return (
    <section aria-label={`${p.symbol} exits`} className="space-y-4">
      <div>
        <label htmlFor={id} className="label mb-1.5 block">
          Stop loss
        </label>
        <span className="relative block">
          <Affix className="left-3">$</Affix>
          <Input
            id={id}
            type="number"
            inputMode="decimal"
            min={0}
            step="any"
            placeholder="None"
            value={stopText}
            onChange={(e) => setTyped(e.target.value)}
            aria-invalid={!!stopError || undefined}
            aria-describedby={`${id}-hint`}
            className="h-11 pl-7 font-mono tabular-nums sm:h-10"
          />
        </span>
        <p id={`${id}-hint`} className={cx('mt-1 text-[12px]', stopError ? 'text-down' : 'text-muted')}>
          {stopError || (stop == null ? 'Without a stop, R targets have nothing to measure.' : p.exits?.trail?.armed ? 'The trail only ever tightens this. To loosen it, change the trail and set the stop.' : 'Closes whatever is still open.')}
        </p>
      </div>
      <ExitsFields draft={draft} onChange={setDraft} read={read} context={context} symbol={p.symbol} />
      {refused && (
        <p role="alert" className="text-[12px] text-down">
          {refused}
        </p>
      )}
      <Button className="h-11 w-full" loading={busy} disabled={!!read.error || !!stopError} onClick={() => void save()}>
        Save exits
      </Button>
    </section>
  )
}
