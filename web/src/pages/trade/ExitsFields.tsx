// The exits form: scale-out targets, the break-even move and the trailing stop. Shared by the ticket's "Exits"
// disclosure (useTicketExits), a staged entry and an open position (PositionExits); lib/exits.ts reads what is typed.
import { useId, useState, type ReactNode } from 'react'
import { IconChevron, IconPlus, IconX } from '../../components/ui/icons'
import { Input, Select } from '../../components/ui/Input'
import { cx } from '../../lib/cx'
import { dirOf, ladderOf, MAX_TARGETS, NO_EXITS, planText, planLevels, readExits, type ExitContext, type ExitDraft, type ExitRead, type TrailInterval, type TrailKind } from '../../lib/exits'
import { fmtPrice, fmtQty, fmtUsd } from '../../lib/format'
import { BINANCE_FEE, onBinance } from '../../lib/binance'
import { useInstruments } from '../../lib/instruments'
import { usePortfolio } from '../../lib/portfolio'
import type { Side } from '../../lib/types'
import { FEE_RATE } from './util'

/** A small choice: 44 px tall on a phone, compact from sm up. */
export function Choice<T extends string>({ label, value, onChange, items }: { label: string; value: T; onChange: (v: T) => void; items: { value: T; label: string }[] }) {
  return (
    <div role="group" aria-label={label} className="inline-flex rounded-lg border border-border bg-surface-2 p-0.5">
      {items.map((i) => (
        <button
          key={i.value}
          type="button"
          aria-pressed={i.value === value}
          onClick={() => onChange(i.value)}
          className={cx(
            'h-10 min-w-11 rounded-md px-3 text-xs font-medium whitespace-nowrap transition-colors sm:h-7 sm:px-2.5',
            i.value === value ? 'bg-surface text-text shadow-[0_1px_2px_rgb(0_0_0/0.08)]' : 'text-muted hover:text-text',
          )}
        >
          {i.label}
        </button>
      ))}
    </div>
  )
}

const chip =
  'inline-flex h-11 items-center gap-1.5 rounded-lg border border-border px-3 text-[12.5px] text-muted transition-colors hover:border-muted/50 hover:bg-surface-2 hover:text-text sm:h-8'

export function Affix({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <span aria-hidden="true" className={cx('pointer-events-none absolute top-1/2 -translate-y-1/2 font-mono text-[12.5px] text-muted', className)}>
      {children}
    </span>
  )
}

export function ExitsFields({
  draft: d,
  onChange,
  read,
  context: c,
  symbol,
  shares = 'the position',
}: {
  draft: ExitDraft
  onChange: (d: ExitDraft) => void
  read: ExitRead
  context: ExitContext
  symbol: string
  shares?: string // what a share is a share of
}) {
  const id = useId()
  const set = (patch: Partial<ExitDraft>) => onChange({ ...d, ...patch })
  const row = (i: number, patch: Partial<ExitDraft['rows'][number]>) => set({ rows: d.rows.map((r, j) => (j === i ? { ...r, ...patch } : r)) })
  const verb = c.dir > 0 ? 'sells' : 'buys back'
  return (
    <div className="space-y-4">
      <fieldset className="min-w-0">
        <legend className="label mb-1.5">Targets</legend>
        {d.rows.length > 0 && (
          <div className="mb-2 flex items-center justify-between gap-2">
            <span className="text-[12px] text-muted">Set each by</span>
            <Choice
              label="Set targets by"
              value={d.unit}
              onChange={(unit) => set({ unit, rows: d.rows.map((r) => ({ ...r, at: '' })) })}
              items={[
                { value: 'price', label: 'Price' },
                { value: 'r', label: 'R multiple' },
              ]}
            />
          </div>
        )}
        <ol className="space-y-2">
          {d.rows.map((r, i) => {
            const x = read.rows[i]
            const typed = r.at.trim() !== ''
            return (
              <li key={i}>
                <div className="grid grid-cols-[minmax(0,1fr)_92px_44px] items-center gap-2">
                  <span className="relative">
                    <Affix className="left-3">{d.unit === 'price' ? '$' : 'R'}</Affix>
                    <Input
                      type="number"
                      inputMode="decimal"
                      min={0}
                      step="any"
                      aria-label={`Target ${i + 1} ${d.unit === 'price' ? 'price' : 'in R'}`}
                      aria-invalid={(typed && !!x?.error) || undefined}
                      aria-describedby={`${id}-${i}`}
                      value={r.at}
                      onChange={(e) => row(i, { at: e.target.value })}
                      className="h-11 pl-7 font-mono tabular-nums sm:h-10"
                    />
                  </span>
                  <span className="relative">
                    <Input
                      type="number"
                      inputMode="decimal"
                      min={0}
                      max={100}
                      step="any"
                      aria-label={`Target ${i + 1} share of ${shares}, percent`}
                      value={r.share}
                      onChange={(e) => row(i, { share: e.target.value })}
                      className="h-11 pr-7 text-right font-mono tabular-nums sm:h-10"
                    />
                    <Affix className="right-3">%</Affix>
                  </span>
                  <button
                    type="button"
                    aria-label={`Remove target ${i + 1}`}
                    onClick={() => set({ rows: d.rows.filter((_, j) => j !== i), breakEven: d.breakEven && d.rows.length > 1 })}
                    className="grid size-11 place-items-center rounded-lg text-muted transition-colors hover:bg-surface-2 hover:text-text"
                  >
                    <IconX size={15} />
                  </button>
                </div>
                <p id={`${id}-${i}`} className={cx('mt-1 text-[12px] leading-snug', typed && x?.error ? 'text-down' : 'text-muted')}>
                  {typed && x?.error
                    ? x.error
                    : x?.price && x.qty > 0
                      ? `${d.unit === 'r' ? `${fmtPrice(x.price)}: ` : ''}${verb} ${fmtQty(x.qty)} ${symbol}, est. ${fmtUsd(x.pnl, { sign: true })}`
                      : d.unit === 'r'
                        ? 'R is the distance from your entry to the stop.'
                        : 'The price that takes this share off.'}
                </p>
              </li>
            )
          })}
        </ol>
        <div className="mt-2 flex flex-wrap items-center gap-2">
          {d.rows.length < MAX_TARGETS && (
            <button
              type="button"
              className={chip}
              onClick={() => set({ rows: [...d.rows, { at: '', share: String(d.rows.length ? Math.max(0, Math.floor(read.rest)) || '' : 50) }] })}
            >
              <IconPlus size={14} /> Add a target
            </button>
          )}
          {d.rows.length === 0 && (
            <button type="button" className={chip} onClick={() => onChange(ladderOf(d, c))}>
              Three equal steps
            </button>
          )}
          {d.rows.length > 0 && read.rest > 0 && <span className="text-[12px] text-muted">{read.rest}% stays open for the stop.</span>}
        </div>
        {d.rows.length > 0 && (
          <label className="mt-1 flex min-h-11 cursor-pointer items-center gap-2.5 text-[13px] text-text">
            <input type="checkbox" checked={d.breakEven} onChange={(e) => set({ breakEven: e.target.checked })} className="size-4 accent-[var(--accent)]" />
            <span>
              Move the stop to break-even after target 1 <span className="text-muted">(fees included)</span>
            </span>
          </label>
        )}
      </fieldset>

      <fieldset className="min-w-0">
        <legend className="label mb-1.5">Trailing stop</legend>
        <Choice<TrailKind>
          label="Trail kind"
          value={d.trail}
          onChange={(trail) => set({ trail, by: trail === d.trail ? d.by : trail === 'pct' ? '5' : trail === 'atr' ? '2' : '' })}
          items={[
            { value: 'off', label: 'Off' },
            { value: 'pct', label: 'Percent' },
            { value: 'atr', label: 'ATR' },
          ]}
        />
        {d.trail !== 'off' && (
          <>
            <div className={cx('mt-2 grid gap-2', d.trail === 'atr' ? 'grid-cols-3' : 'grid-cols-2')}>
              <Small id={`${id}-by`} label={d.trail === 'pct' ? 'Trail by' : 'Times ATR'}>
                <Input id={`${id}-by`} type="number" inputMode="decimal" min={0} step="any" value={d.by} onChange={(e) => set({ by: e.target.value })} className="h-11 pr-7 font-mono tabular-nums sm:h-10" />
                <Affix className="right-3">{d.trail === 'pct' ? '%' : '×'}</Affix>
              </Small>
              {d.trail === 'atr' && (
                <Small id={`${id}-bars`} label="Bars">
                  <Select id={`${id}-bars`} value={d.interval} onChange={(e) => set({ interval: e.target.value as TrailInterval })} className="h-11 sm:h-10">
                    <option value="1h">1 hour</option>
                    <option value="4h">4 hours</option>
                    <option value="1d">1 day</option>
                  </Select>
                </Small>
              )}
              <Small id={`${id}-arm`} label="Start at profit">
                <Input id={`${id}-arm`} type="number" inputMode="decimal" min={0} step="any" placeholder="0" value={d.arm} onChange={(e) => set({ arm: e.target.value })} className="h-11 pr-7 font-mono tabular-nums sm:h-10" />
                <Affix className="right-3">%</Affix>
              </Small>
            </div>
            <p className="mt-1.5 text-[12px] leading-snug text-muted">
              {d.trail === 'pct' ? 'Follows the best price at this distance' : `Follows the best price at this many average ${{ '1h': 'hourly', '4h': '4-hour', '1d': 'daily' }[d.interval]} ranges, measured once`}, only ever tighter. 0% profit starts it at once.
            </p>
          </>
        )}
      </fieldset>

      {read.error && (d.trail !== 'off' || d.rows.some((r) => r.at.trim() !== '')) && !read.rows.some((r) => r.error) && (
        <p role="alert" className="text-[12px] text-down">
          {read.error}
        </p>
      )}
      <p className="text-[12px] leading-snug text-muted">Checked here every 15 s at the last price, so a quick wick is missed and a gap fills past the level. A real venue checks all the time.</p>
    </div>
  )
}

function Small({ id, label, children }: { id: string; label: string; children: ReactNode }) {
  return (
    <div className="min-w-0">
      <label htmlFor={id} className="mb-1 block text-[12px] text-muted">
        {label}
      </label>
      <span className="relative block">{children}</span>
    </div>
  )
}

/** The share of its value a fill of `symbol` pays in this account: on a perp account, its exchange's own fee. */
export function useFeeRate(symbol: string) {
  const perp = usePortfolio().portfolio?.perp
  const venue = useInstruments().bySymbol[symbol]?.venue
  return !perp ? FEE_RATE : onBinance(symbol, venue) ? BINANCE_FEE : perp.feeRate
}

/**
 * The ticket's exits: one line, "Exits", with the form behind it. `field` is what to mount, `plan` what to send, and
 * `error` holds the order back while something typed can't be sent. `after` is the signed position the order would leave;
 * `pair` is where the other order of a pair would open it, which the same exits must fit.
 */
export function useTicketExits({
  symbol,
  side,
  price,
  after,
  entry,
  stop,
  pair,
}: {
  symbol: string
  side: Side
  price: number
  after: number
  entry: number
  stop: number | null
  pair?: { price: number; stop: number | null }
}) {
  const [draft, setDraft] = useState(NO_EXITS)
  const [open, setOpen] = useState(false)
  const id = useId()
  const feeRate = useFeeRate(symbol)
  const dir = after > 0 ? 1 : after < 0 ? -1 : dirOf(side)
  const context: ExitContext = { dir, price, entry, stop, qty: Math.abs(after), feeRate }
  const read = readExits(draft, context)
  const none = !draft.rows.length && draft.trail === 'off'
  const misfit = pair && !read.error ? readExits(draft, { ...context, price: pair.price, entry: pair.price, stop: pair.stop }).error : undefined
  const error = read.error ?? (misfit && `At the second price: ${misfit}`)
  const field = (
    <div className="rounded-lg border border-border">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen(!open)}
        className="flex min-h-11 w-full items-center justify-between gap-3 rounded-lg px-3 text-left text-[13px] transition-colors hover:bg-surface-2"
      >
        <span className="font-medium text-text">Exits</span>
        <span className="flex min-w-0 items-center gap-2 text-[12px]">
          <span className={cx('truncate', !open && error ? 'text-down' : 'text-muted')}>
            {none ? 'Targets, break-even, trailing stop' : error ? 'Needs a fix' : planText(read.plan)}
          </span>
          <IconChevron size={14} className={cx('shrink-0 text-muted transition-transform duration-150', open ? '-rotate-90' : 'rotate-90')} />
        </span>
      </button>
      {open && (
        <div id={id} className="border-t border-border p-3">
          <ExitsFields draft={draft} onChange={setDraft} read={read} context={context} symbol={symbol} />
          {misfit && (
            <p role="alert" className="mt-2 text-[12px] text-down">
              {error}
            </p>
          )}
        </div>
      )}
    </div>
  )
  return { field, plan: read.plan, levels: planLevels(read, context), error, reset: () => setDraft(NO_EXITS) }
}
