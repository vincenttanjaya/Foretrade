// The headline figures and the filters, shared by the journal's tabs.
import { useState } from 'react'
import { Button } from '../../components/ui/Button'
import { Select } from '../../components/ui/Input'
import { Stat } from '../../components/ui/Stat'
import { fmtPct, fmtUsd } from '../../lib/format'
import { fmtR, MIN_TRADES, type Account, type JournalFilter, type Range, type Stats, type Summary } from '../../lib/journal'
import { TOUCH } from './parts'

/** Why the figures below are shown as ranges. */
export function EarlyNote({ n }: { n: number }) {
  if (n >= MIN_TRADES) return null
  return (
    <p className="mb-4 rounded-lg border border-border bg-accent-soft/60 px-3.5 py-2.5 text-[13px] leading-relaxed text-text">
      <strong className="font-medium">Too early to judge.</strong> {n === 0 ? 'No trade has closed yet.' : `${n} closed ${n === 1 ? 'trade is' : 'trades are'} not enough to tell skill from luck.`} From {MIN_TRADES} on, these numbers start to mean something.
    </p>
  )
}

const between = (r: Range | null | undefined, show: (n: number) => string) =>
  r?.low != null && r.high != null ? `likely ${show(r.low)} to ${show(r.high)}` : r ? 'too few to give a range' : undefined

/** The headline figures of a set of trades, each with the range its sample leaves open. */
export function Figures({ s }: { s: Summary }) {
  const usd = (n: number) => fmtUsd(n, { decimals: Math.abs(n) >= 1000 ? 0 : 2 })
  const pct = (n: number) => fmtPct(n, { decimals: 0 })
  return (
    <dl className="grid grid-cols-2 gap-x-4 gap-y-5 md:grid-cols-4">
      <Stat label="Result after costs" value={fmtUsd(s.pnl, { sign: true })} tone={s.pnl > 0 ? 'up' : s.pnl < 0 ? 'down' : 'neutral'} sub={`${s.trades} closed ${s.trades === 1 ? 'trade' : 'trades'}`} />
      <Stat label="Trades that won" value={s.winRate ? pct(s.winRate.value) : '—'} sub={between(s.winRate, pct)} />
      <Stat label="Average per trade" value={s.expectancy ? fmtUsd(s.expectancy.value, { sign: true }) : '—'} sub={between(s.expectancy, usd)} />
      <Stat label="Average in R" value={fmtR(s.expectancyR?.value)} sub={s.expectancyR ? (between(s.expectancyR, fmtR) ?? '') + ` · ${s.expectancyR.n} with a stop` : 'needs trades with a stop'} />
      <Stat label="Average win / loss" value={<span className="text-base sm:text-xl">{s.avgWin == null ? '—' : usd(s.avgWin)} / {s.avgLoss == null ? '—' : usd(Math.abs(s.avgLoss))}</span>} />
      <Stat label="Won per $1 lost" value={s.profitFactor == null ? '—' : fmtUsd(s.profitFactor)} sub={s.profitFactor == null ? 'no losing trade yet' : 'above $1 is a profit'} />
      <Stat label="Largest drop" value={s.drawdown ? usd(s.drawdown.usd) : '—'} sub={s.drawdown ? (s.drawdown.recovered ? 'since won back' : 'not won back yet') : 'the total never fell'} />
      <Stat label="Costs" value={usd(s.fees - s.funding)} sub={s.feesPct == null || s.fundingPct == null ? 'fees and funding' : `${pct(s.feesPct + s.fundingPct)} of gross profit`} />
    </dl>
  )
}

const DAY = 86_400_000
export const localDay = (t: number) => new Date(t).toLocaleDateString('en-CA') // YYYY-MM-DD where the user is
const PERIODS = [['', 'All time'], ['7', 'Last 7 days'], ['30', 'Last 30 days'], ['90', 'Last 90 days']] as const

type Picks = { period: string; symbol: string; setup: string; side: '' | 'long' | 'short'; since: '' | 'reset' }
const NONE: Picks = { period: '', symbol: '', setup: '', side: '', since: '' }

export function useFilter(account: Account) {
  const [picks, setPicks] = useState(NONE)
  const f: JournalFilter = {
    account,
    symbol: picks.symbol || undefined,
    setup: picks.setup || undefined,
    side: picks.side || undefined,
    since: picks.since || undefined,
    from: picks.period ? localDay(Date.now() - (Number(picks.period) - 1) * DAY) : undefined,
  }
  return { picks, set: (p: Partial<Picks>) => setPicks((old) => ({ ...old, ...p })), clear: () => setPicks(NONE), filter: f, active: Object.values(picks).some(Boolean) }
}

/** The filter menus both tabs share; `all` holds what there is to pick from. */
export function Filters({ all, f }: { all: Stats; f: ReturnType<typeof useFilter> }) {
  const keys = (by: string) => all.groups.find((g) => g.by === by)?.rows.map((r) => r.key) ?? []
  const menu = 'h-11 md:h-9 md:text-[13px]'
  return (
    <div className="mb-5 grid grid-cols-2 gap-2 sm:flex sm:flex-wrap [&>select]:sm:w-auto [&>select]:sm:max-w-52">
      <Select aria-label="Period" className={menu} value={f.picks.period} onChange={(e) => f.set({ period: e.target.value })}>
        {PERIODS.map(([v, label]) => <option key={v} value={v}>{label}</option>)}
      </Select>
      <Select aria-label="Symbol" className={menu} value={f.picks.symbol} onChange={(e) => f.set({ symbol: e.target.value })}>
        <option value="">All symbols</option>
        {keys('symbol').map((s) => <option key={s}>{s}</option>)}
      </Select>
      <Select aria-label="Setup" className={menu} value={f.picks.setup} onChange={(e) => f.set({ setup: e.target.value })}>
        <option value="">All setups</option>
        {keys('setup').map((s) => <option key={s} value={s}>{s === 'none' ? 'No setup tag' : s}</option>)}
      </Select>
      <Select aria-label="Side" className={menu} value={f.picks.side} onChange={(e) => f.set({ side: e.target.value as Picks['side'] })}>
        <option value="">Long and short</option>
        <option value="long">Long</option>
        <option value="short">Short</option>
      </Select>
      {all.beforeReset + all.cutByReset > 0 && (
        <Select aria-label="Account history" className={menu} value={f.picks.since} onChange={(e) => f.set({ since: e.target.value as Picks['since'] })}>
          <option value="">With accounts before a reset</option>
          <option value="reset">Since the last reset</option>
        </Select>
      )}
      {f.active && <Button variant="ghost" size="sm" className={TOUCH} onClick={f.clear}>Clear</Button>}
    </div>
  )
}
