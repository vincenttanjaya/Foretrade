import { useState } from 'react'
import { IconChevron } from '../../components/ui/icons'
import { cx } from '../../lib/cx'
import { fmtUsd } from '../../lib/format'
import type { Day } from '../../lib/journal'

const WEEK = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']
const iso = (y: number, m: number, d: number) => new Date(Date.UTC(y, m, d)).toISOString().slice(0, 10)
const long = (date: string) => new Date(`${date}T00:00:00Z`).toLocaleDateString('en-US', { weekday: 'long', month: 'long', day: 'numeric', timeZone: 'UTC' })
/** "+$1.2K": short enough for a day's cell on a phone, with the sign always written. */
const short = (n: number) => (Math.abs(n) < 0.5 ? '$0' : `${n > 0 ? '+' : '−'}${fmtUsd(Math.abs(n), { compact: true, decimals: Math.abs(n) < 1000 ? 0 : 1 })}`)

/**
 * A month of daily results. The sign is written on every day and the tint only repeats it, stronger for a larger day,
 * so nothing hangs on telling red from green. A day with trades is a button that shows them.
 */
export function Calendar({ days, today, picked, onPick }: { days: Day[]; today: string; picked: string; onPick: (date: string) => void }) {
  const last = days.at(-1)?.date ?? today
  const [month, setMonth] = useState(() => last.slice(0, 7))
  const [y, m] = month.split('-').map(Number)
  const byDate = new Map(days.map((d) => [d.date, d]))
  const first = (new Date(Date.UTC(y, m - 1, 1)).getUTCDay() + 6) % 7
  const count = new Date(Date.UTC(y, m, 0)).getUTCDate()
  const cells = [...Array<null>(first).fill(null), ...Array.from({ length: count }, (_, i) => iso(y, m - 1, i + 1))]
  const inMonth = days.filter((d) => d.date.startsWith(month))
  const total = inMonth.reduce((a, d) => a + d.pnl, 0)
  const trades = inMonth.reduce((a, d) => a + d.trades, 0)
  const top = Math.max(1, ...inMonth.map((d) => Math.abs(d.pnl)))
  const shift = (by: number) => setMonth(iso(y, m - 1 + by, 1).slice(0, 7))
  const name = new Date(Date.UTC(y, m - 1, 1)).toLocaleDateString('en-US', { month: 'long', year: 'numeric', timeZone: 'UTC' })
  const oldest = days[0]?.date.slice(0, 7) ?? month

  return (
    <section aria-label="Results by day">
      <div className="flex items-center justify-between gap-2">
        <h3 className="font-display text-[19px] font-medium text-text" aria-live="polite">{name}</h3>
        <div className="flex gap-1">
          <Arrow label="Previous month" back disabled={month <= oldest} onClick={() => shift(-1)} />
          <Arrow label="Next month" disabled={month >= today.slice(0, 7)} onClick={() => shift(1)} />
        </div>
      </div>
      <p className="mb-3 text-[12.5px] text-muted">
        {trades ? `${fmtUsd(total, { sign: true })} from ${trades} closed ${trades === 1 ? 'trade' : 'trades'}` : 'No trade closed this month'}
      </p>
      <div role="table" aria-label={name}>
        <div role="row" className="grid grid-cols-7 gap-1">
          {WEEK.map((d) => <div key={d} role="columnheader" className="pb-1 text-center font-mono text-[10.5px] text-muted uppercase">{d}</div>)}
        </div>
        <div className="space-y-1" role="rowgroup">
          {Array.from({ length: Math.ceil(cells.length / 7) }, (_, w) => (
            <div key={w} role="row" className="grid grid-cols-7 gap-1">
              {Array.from({ length: 7 }, (_, i) => {
                const date = cells[w * 7 + i]
                if (!date) return <div key={i} role="cell" />
                const d = byDate.get(date)
                const label = d && `${long(date)}: ${d.pnl < 0 ? 'lost' : 'made'} ${fmtUsd(Math.abs(d.pnl))} in ${d.trades} ${d.trades === 1 ? 'trade' : 'trades'}`
                const box = cx('flex h-12 w-full min-w-0 flex-col items-center justify-center rounded-lg border md:h-14', date === picked ? 'border-ink' : date === today ? 'border-accent' : 'border-transparent')
                const n = <span className={cx('text-[11px] leading-none', d ? 'text-text' : 'text-muted')}>{Number(date.slice(8))}</span>
                return (
                  <div key={i} role="cell" className="min-w-0">
                    {d ? (
                      <button type="button" aria-label={label} title={label} aria-pressed={date === picked} onClick={() => onPick(date === picked ? '' : date)} className={cx(box, 'hover:border-muted/60')} style={{ background: tint(d.pnl, top) }}>
                        {n}
                        <span className="mt-1 max-w-full truncate font-mono text-[10.5px] leading-none font-medium text-text tabular-nums md:text-[12px]">{short(d.pnl)}</span>
                      </button>
                    ) : (
                      <div className={cx(box, date <= today && 'bg-surface-2/60')}>{n}</div>
                    )}
                  </div>
                )
              })}
            </div>
          ))}
        </div>
      </div>
    </section>
  )
}

function tint(pnl: number, top: number) {
  const strength = Math.round(14 + 30 * Math.sqrt(Math.abs(pnl) / top))
  return pnl === 0 ? 'var(--surface-2)' : `color-mix(in srgb, var(${pnl > 0 ? '--up' : '--down'}) ${strength}%, var(--surface))`
}

function Arrow({ label, back, ...rest }: { label: string; back?: boolean; disabled: boolean; onClick: () => void }) {
  return (
    <button type="button" aria-label={label} className="grid size-11 place-items-center rounded-lg text-muted hover:bg-surface-2 hover:text-text disabled:pointer-events-none disabled:opacity-35 md:size-9" {...rest}>
      <IconChevron size={18} className={back ? 'rotate-180' : undefined} />
    </button>
  )
}
