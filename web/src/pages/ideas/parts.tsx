// Small pieces the ideas list, a stock's page and the trade page's card share.
import type { ComponentType, ReactNode } from 'react'
import { Badge, type BadgeTone } from '../../components/ui/Badge'
import { IconAlert, IconCheck, IconChevron, IconInfo, IconX } from '../../components/ui/icons'
import { cx } from '../../lib/cx'
import { FIT_LABEL, type Check, type Fit, type Part, type PartSum, type Verdict } from '../../lib/value'

const FIT_TONE: Record<Fit, BadgeTone> = { fits: 'accent', fits_warnings: 'accent', close: 'neutral', no: 'outline', not_enough: 'outline' }

export const FitBadge = ({ fit }: { fit: Fit }) => <Badge tone={FIT_TONE[fit]}>{FIT_LABEL[fit]}</Badge>

const ANSWER: Record<Verdict, { word: string; icon: ComponentType<{ size?: number }>; tone: string }> = {
  pass: { word: 'Yes', icon: IconCheck, tone: 'text-up' },
  mixed: { word: 'Partly', icon: IconInfo, tone: 'text-accent-ink' },
  fail: { word: 'No', icon: IconX, tone: 'text-down' },
  unknown: { word: 'Unknown', icon: IconInfo, tone: 'text-muted' },
}

/** A part's answer in words with its tally, never colour alone: "Good business: Yes 7/7". */
export function PartAnswer({ label, part }: { label: string; part: PartSum }) {
  const a = ANSWER[part.verdict]
  return (
    <div className="min-w-0">
      <dt className="text-[12px] text-muted">{label}</dt>
      <dd className={cx('mt-0.5 flex items-center gap-1 text-[13.5px] font-medium', a.tone)}>
        <a.icon size={14} />
        {a.word}
        {part.made > 0 && <span className="font-mono text-[11px] font-normal text-muted">{part.passed}/{part.made}</span>}
      </dd>
    </div>
  )
}

export const partSum = (p: Part): PartSum => ({ verdict: p.verdict, passed: p.passed, made: p.passed + p.failed })

const STATE = {
  pass: { icon: IconCheck, tone: 'text-up', word: 'Passed' },
  fail: { icon: IconX, tone: 'text-down', word: 'Failed' },
  unknown: { icon: IconInfo, tone: 'text-muted', word: 'Not known' },
  na: { icon: IconInfo, tone: 'text-muted', word: 'Does not apply' },
  raised: { icon: IconAlert, tone: 'text-down', word: 'Warning' },
  clear: { icon: IconCheck, tone: 'text-muted', word: 'Clear' },
} as const

/** A fold-out with a full-height touch target and a chevron that says it opens. */
export const Fold = ({ title, children }: { title: ReactNode; children: ReactNode }) => (
  <details className="group/fold">
    <summary className="flex min-h-11 cursor-pointer list-none items-center gap-1.5 text-[13.5px] font-medium text-text hover:text-accent-ink [&::-webkit-details-marker]:hidden">
      <IconChevron size={15} className="shrink-0 text-muted transition-transform group-open/fold:rotate-90" />
      {title}
    </summary>
    {children}
  </details>
)

/** One line of evidence: its state (an icon with a name), what was asked, and the numbers behind the answer. */
export function Evidence({ state, label, children, must }: { state: keyof typeof STATE; label: string; children: ReactNode; must?: boolean }) {
  const s = STATE[state]
  return (
    <li className="flex gap-2.5 py-2.5">
      <span role="img" aria-label={s.word} className={cx('mt-0.5 shrink-0', s.tone)}>
        <s.icon size={15} />
      </span>
      <div className="min-w-0 text-[13.5px] leading-snug">
        <p className="font-medium text-text">
          {label}
          {must && <span className="ml-1.5 text-[12px] font-normal text-muted">required</span>}
        </p>
        <p className="mt-0.5 text-[13px] leading-relaxed text-muted [overflow-wrap:anywhere]">{children}</p>
      </div>
    </li>
  )
}

/** One of the three questions with every check behind its answer. */
export function PartCard({ question, part }: { question: string; part: Part }) {
  const a = ANSWER[part.verdict]
  const order = { fail: 0, pass: 1, unknown: 2, na: 3 }
  const checks: Check[] = [...part.checks].sort((x, y) => order[x.state] - order[y.state])
  return (
    <section className="card flex flex-col p-5" aria-label={question}>
      <h2 className="font-display text-[19px] leading-snug font-medium text-text">{question}</h2>
      <p className="mt-1 flex flex-wrap items-center gap-x-2 text-[13.5px]">
        <span className={cx('inline-flex items-center gap-1 font-medium', a.tone)}>
          <a.icon size={15} />
          {a.word}
        </span>
        <span className="text-muted">
          {part.passed + part.failed === 0
            ? 'No check could be made.'
            : `${part.passed} of ${part.passed + part.failed} checks passed${part.unknown ? `, ${part.unknown} not known` : ''}`}
        </span>
      </p>
      {checks.length > 0 && (
        <ul className="mt-3 divide-y divide-border border-t border-border">
          {checks.map((c) => (
            <Evidence key={c.key} state={c.state} label={c.label} must={c.must}>{c.text}</Evidence>
          ))}
        </ul>
      )}
    </section>
  )
}

/** The three questions, in the order they are asked. */
export const QUESTIONS = [
  { key: 'business', short: 'Good business', full: 'Is the business still good?' },
  { key: 'cheap', short: 'Cheap', full: 'Is it cheap?' },
  { key: 'pressure', short: 'Under pressure', full: 'Is it under pressure?' },
] as const
