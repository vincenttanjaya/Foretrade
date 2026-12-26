// What the list of reasons and one reason share: the state in words, where it was written, and one condition.
import type { ComponentType } from 'react'
import { Badge } from '../../../components/ui/Badge'
import { IconAlert, IconCheck, IconInfo, IconX } from '../../../components/ui/icons'
import { cx } from '../../../lib/cx'
import type { Reason, ReasonCondition, ReasonState } from '../../../lib/reasons'
import { RealBadge } from '../../live/PositionCard'

const STATE: Record<ReasonState, { word: string; icon: ComponentType<{ size?: number }>; tone: string }> = {
  broken: { word: 'Broken', icon: IconX, tone: 'bg-down/10 text-down' },
  weakening: { word: 'Weakening', icon: IconAlert, tone: 'bg-accent-soft text-accent-ink' },
  unknown: { word: "Can't tell", icon: IconInfo, tone: 'bg-surface-2 text-muted' },
  true: { word: 'Still true', icon: IconCheck, tone: 'bg-up/10 text-up' },
}

/** The answer, in a word and a sign, never in colour alone. */
export function State({ state, large }: { state: ReasonState; large?: boolean }) {
  const s = STATE[state]
  return (
    <span className={cx('inline-flex shrink-0 items-center gap-1.5 rounded-lg font-medium whitespace-nowrap', s.tone, large ? 'h-9 px-3 text-[15px]' : 'h-7 px-2.5 text-[13px]')}>
      <s.icon size={large ? 17 : 14} />
      {s.word}
    </span>
  )
}

/** Paper or real when it was written on a position, so the two are never mixed up; and a short, which reads the other way round. */
export function Origin({ reason: r }: { reason: Reason }) {
  return (
    <>
      {r.origin === 'real' && <RealBadge />}
      {r.origin === 'paper' && <Badge tone="accent">Paper</Badge>}
      {r.side === 'short' && <Badge tone="down">Short</Badge>}
    </>
  )
}

const CONDITION: Record<ReasonCondition['state'], { word: string; icon: ComponentType<{ size?: number }>; tone: string }> = {
  holding: { word: 'Has not happened', icon: IconCheck, tone: 'text-up' },
  broken: { word: 'Happened', icon: IconX, tone: 'text-down' },
  unknown: { word: "Can't tell", icon: IconInfo, tone: 'text-muted' },
}

export function Condition({ condition: c }: { condition: ReasonCondition }) {
  const s = CONDITION[c.state]
  return (
    <li className="py-3">
      <p className="text-[14px] leading-snug font-medium text-text">{c.label}</p>
      <p className="mt-1 text-[13px] leading-relaxed text-muted [overflow-wrap:anywhere]">
        <span className={cx('mr-1.5 inline-flex items-center gap-1 align-bottom font-medium', s.tone)}>
          <s.icon size={14} />
          {s.word}.
        </span>
        {c.text}
      </p>
    </li>
  )
}
