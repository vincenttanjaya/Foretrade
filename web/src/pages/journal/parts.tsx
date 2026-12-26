// Small pieces the journal's tabs, a trade's page and the prompt after a close share.
import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { AssetIcon } from '../../components/ui/AssetIcon'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { PriceChange } from '../../components/ui/PriceChange'
import { cx } from '../../lib/cx'
import { fmtDate } from '../../lib/format'
import { flagLabel, fmtHold, fmtR, type Account, type JournalTrade, type Range } from '../../lib/journal'

/** At least 44 px to touch on a phone. */
export const TOUCH = 'min-h-11 md:min-h-9'

/** Which money this is. On every journal screen, in words: paper and real must never be confused. */
export function AccountBadge({ account, venue }: { account: Account; venue?: string }) {
  return account === 'paper' ? <Badge tone="accent">Paper</Badge> : <Badge tone="down">Real money{venue ? ` · ${venue}` : ''}</Badge>
}

/** One choice, or several with `multi`; tapping the chosen one clears it. */
export function Chips({
  label,
  items,
  value,
  onChange,
  after,
}: {
  label: string
  items: readonly (readonly [code: string, label: string])[]
  value: string | string[]
  onChange: (next: string | string[]) => void
  after?: ReactNode
}) {
  const multi = Array.isArray(value)
  return (
    <div role="group" aria-label={label} className="flex flex-wrap gap-2">
      {items.map(([code, text]) => {
        const on = multi ? value.includes(code) : value === code
        return (
          <button
            key={code}
            type="button"
            aria-pressed={on}
            onClick={() => onChange(multi ? (on ? value.filter((v) => v !== code) : [...value, code]) : on ? '' : code)}
            className={cx(
              'max-w-full rounded-full border px-3.5 py-1.5 text-left text-[13px] leading-snug break-words transition-colors duration-150',
              TOUCH,
              on ? 'border-accent bg-accent-soft font-medium text-accent-ink' : 'border-border bg-surface text-text hover:border-muted/50 hover:bg-surface-2',
            )}
          >
            {on && <span aria-hidden="true">✓ </span>}
            {text}
          </button>
        )
      })}
      {after}
    </div>
  )
}

/** A figure and the range the sample leaves open, drawn on one scale. The words beside it say the same. */
export function RangeBar({ range, min, max, mid }: { range: Range; min: number; max: number; mid?: number }) {
  const at = (x: number) => `${Math.min(Math.max(((x - min) / (max - min || 1)) * 100, 0), 100)}%`
  const [low, high] = [range.low ?? range.value, range.high ?? range.value]
  return (
    <span aria-hidden="true" className="relative block h-3 w-full min-w-16 rounded-full bg-surface-2">
      {mid != null && <span className="absolute inset-y-0 w-px bg-muted/60" style={{ left: at(mid) }} />}
      <span className="absolute top-1 h-1 rounded-full bg-accent/55" style={{ left: at(low), right: `calc(100% - ${at(high)})` }} />
      <span className="absolute top-0.5 size-2 -translate-x-1/2 rounded-full bg-accent-ink" style={{ left: at(range.value) }} />
    </span>
  )
}

export function Failed({ children, onRetry }: { children: ReactNode; onRetry: () => void }) {
  return (
    <div role="alert" className="flex flex-wrap items-center justify-between gap-3 py-3 text-sm text-muted">
      {children}
      <Button variant="secondary" size="sm" className={TOUCH} onClick={onRetry}>
        Try again
      </Button>
    </div>
  )
}

/** What a trade is called where it is cited: "ETH long, Dec 3". */
export const tradeName = (t: Pick<JournalTrade, 'symbol' | 'side' | 'openedAt'>) =>
  `${t.symbol} ${t.side}, ${new Date(t.openedAt).toLocaleDateString('en-US', { month: 'short', day: 'numeric' })}`

/** Trades named by id: known ones by name, others by number. */
export function Cited({ ids, known }: { ids: string[]; known: Map<string, JournalTrade> }) {
  if (!ids.length) return null
  return (
    <ul aria-label="Trades this is about" className="mt-2.5 flex flex-wrap gap-2">
      {ids.map((id, i) => {
        const t = known.get(id)
        return (
          <li key={id}>
            <Link
              to={`/journal/trades/${encodeURIComponent(id)}`}
              className={cx('inline-flex items-center rounded-lg border border-border bg-surface px-2.5 text-[12.5px] text-text hover:border-muted/50 hover:bg-surface-2', TOUCH)}
            >
              {t ? tradeName(t) : `Trade ${i + 1}`}
            </Link>
          </li>
        )
      })}
    </ul>
  )
}

/** One round trip in a list; the whole row opens its page. */
export function TradeRow({ trade: t }: { trade: JournalTrade }) {
  const flags = t.flags.slice(0, 2)
  const noted = t.note && (t.note.setup || t.note.rating || t.note.feeling || t.note.text || t.note.mistakes.length > 0)
  return (
    <li className="relative">
      <Link to={`/journal/trades/${encodeURIComponent(t.id)}`} className="flex min-h-16 items-center gap-3 px-4 py-3 transition-colors hover:bg-surface-2 md:px-5">
        <AssetIcon symbol={t.symbol} size={32} />
        <span className="min-w-0 flex-1">
          <span className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
            <span className="font-medium text-text">
              {t.symbol} {t.side}
            </span>
            {t.status === 'open' && <Badge tone="accent">Open</Badge>}
            {t.status === 'reset' && <Badge tone="outline">Cut off by a reset</Badge>}
            {t.status === 'partial' && <Badge tone="outline">Fills missing</Badge>}
            {t.note?.setup && <span className="min-w-0 truncate rounded-md bg-surface-2 px-1.5 py-0.5 text-[12px] text-muted">{t.note.setup}</span>}
          </span>
          <span className="mt-1 block text-[12.5px] leading-snug text-muted">
            {t.account === 'real' && t.venue && `${t.venue} · `}
            {t.status === 'partial' ? `Opened ${fmtDate(t.openedAt)}` : `${fmtDate(t.closedAt ?? t.openedAt)} · held ${fmtHold(t.holdSec)}`}
            {flags.map((f) => ` · ${flagLabel(f)}`)}
            {!noted && t.status !== 'reset' && <span className="text-accent-ink"> · Add a note</span>}
          </span>
        </span>
        <span className="shrink-0 text-right">
          {t.status === 'reset' || t.status === 'partial' ? (
            <span className="text-[12.5px] text-muted">{t.status === 'reset' ? 'No result' : 'Not known'}</span>
          ) : (
            <PriceChange value={t.pnl} kind="usd" className="text-sm font-medium" />
          )}
          <span className="mt-1 block font-mono text-[12px] text-muted tabular-nums">{t.status === 'reset' || t.status === 'partial' ? '' : t.status === 'open' ? 'so far' : t.r == null ? '' : fmtR(t.r)}</span>
        </span>
      </Link>
    </li>
  )
}
