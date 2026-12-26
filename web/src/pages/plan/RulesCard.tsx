import { Link } from 'react-router'
import { buttonClass } from '../../components/ui/Button'
import { Card } from '../../components/ui/Card'
import { IconArrowRight } from '../../components/ui/icons'
import { fmtUsd } from '../../lib/format'
import { usePlanToday } from './RiskBlock'

const usd = (x: number) => fmtUsd(x, { decimals: Math.abs(x) >= 100 ? 0 : 2 })

/** The way in from /account: one line on where the rules stand. Hidden on an API without them. */
export function RulesCard() {
  const today = usePlanToday()
  if (!today) return null
  const { day, rules } = today
  return (
    <Card className="mt-6 flex flex-wrap items-center justify-between gap-x-6 gap-y-3 p-5">
      <div className="min-w-0">
        <div className="label mb-1">My rules</div>
        <p className="text-[14px] leading-snug text-text">
          {rules === 0 ? 'No limits set yet. Decide now what stops you on a bad day.' : `${rules} ${rules === 1 ? 'rule' : 'rules'} on.`}
          {rules > 0 && (day.hit ? ` Today’s limit${day.limitUsd != null ? ` of ${usd(day.limitUsd)}` : ''} is reached.` : day.pnl != null && day.limitUsd != null && ` Today ${fmtUsd(day.pnl, { sign: true, decimals: 0 })}, limit ${usd(day.limitUsd)}.`)}
        </p>
      </div>
      <Link to="/account/rules" className={buttonClass('secondary', 'lg')}>
        {rules === 0 ? 'Set my rules' : 'Open my rules'} <IconArrowRight size={16} />
      </Link>
    </Card>
  )
}
