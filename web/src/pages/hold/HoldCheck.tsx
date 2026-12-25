import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { cx } from '../../lib/cx'
import { BLANK, holdPath, holdPlan, type HoldPlan, type HoldSide } from '../../lib/hold'

/**
 * One line for a ticket or an idea: how past holds of this symbol ended at this isolated leverage, and the way to the
 * planner. Shows nothing until it is known, and nothing when it can't be.
 */
export function HoldCheck({ symbol, side = 'long', leverage, days = BLANK.days, className }: { symbol: string; side?: HoldSide; leverage: number; days?: number; className?: string }) {
  const [plan, setPlan] = useState<{ key: string; plan: HoldPlan } | null>(null)
  const key = `${symbol} ${side} ${leverage} ${days}`
  useEffect(() => {
    const ctrl = new AbortController()
    const timer = setTimeout(() => {
      holdPlan({ ...BLANK, symbol, side, leverage, days }, ctrl.signal).then(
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
  return (
    <div className={cx('rounded-lg border border-border px-3 py-2.5 text-[12.5px] leading-relaxed text-text', plan.key !== key && 'opacity-60', className)}>
      <p>{plan.plan.answer.slice(0, 2).join(' ')}</p>
      <Link to={holdPath({ symbol, side, leverage, days })} className="-my-1 inline-flex min-h-11 items-center font-medium text-accent-ink hover:underline">
        Plan a hold you can outlast
      </Link>
    </div>
  )
}
