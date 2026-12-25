import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { cx } from '../../lib/cx'
import { BLANK, fmtShare, fmtTimes, holdPath, holdPlan, type HoldPlan, type HoldSide } from '../../lib/hold'

/**
 * One line for a ticket or an idea: how past holds of this symbol ended at this isolated leverage, and the way to the
 * planner. `size` is the position in USD; without one no dollars are named. Shows nothing until it is known, and
 * nothing when it can't be.
 */
export function HoldCheck({ symbol, side = 'long', leverage, days = BLANK.days, size, className }: { symbol: string; side?: HoldSide; leverage: number; days?: number; size?: number; className?: string }) {
  const [plan, setPlan] = useState<{ key: string; plan: HoldPlan } | null>(null)
  const margin = size == null ? 0 : Math.round((size / leverage) * 100) / 100
  const sized = margin >= 10 && margin <= 10_000_000 // what the planner takes
  const money = sized ? margin : BLANK.money
  const key = `${symbol} ${side} ${leverage} ${days} ${money}`
  useEffect(() => {
    const ctrl = new AbortController()
    const timer = setTimeout(() => {
      holdPlan({ ...BLANK, symbol, side, leverage, days, money }, ctrl.signal).then(
        (p) => setPlan({ key, plan: p }),
        () => {}, // the planner itself says what is wrong
      )
    }, 400) // a slider sends its last stop only
    return () => {
      clearTimeout(timer)
      ctrl.abort()
    }
  }, [key])

  if (!plan || plan.plan.symbol !== symbol || plan.plan.all.n === 0) return null
  const { answer, setup } = plan.plan
  const more = !setup.more ? '' : sized ? answer[1] : `At an effective ${fmtTimes(setup.more.effective)}: ${fmtShare(setup.more.rung.liquidatedPct)}.`
  return (
    <div className={cx('rounded-lg border border-border px-3 py-2.5 text-[12.5px] leading-relaxed text-text', plan.key !== key && 'opacity-60', className)}>
      <p>
        {answer[0]} {more}
      </p>
      <Link to={holdPath({ symbol, side, leverage, days, ...(sized && { money }) })} className="-my-1 inline-flex min-h-11 items-center font-medium text-accent-ink hover:underline">
        Plan a hold you can outlast
      </Link>
    </div>
  )
}
