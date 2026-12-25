import { useId, useState } from 'react'
import { AssetIcon } from '../../components/ui/AssetIcon'
import { Badge } from '../../components/ui/Badge'
import { IconChevron } from '../../components/ui/icons'
import { certaintyText, dangerText, eventTime, movesText, type CalendarEvent, type EventKind } from '../../lib/calendar'
import { cx } from '../../lib/cx'
import { EventDetails } from './EventDetails'

const KIND: Record<EventKind, string> = { earnings: 'Earnings', macro: 'Economy', holiday: 'Closed', halfDay: 'Early close', expiry: 'Options' }

/** One event of the agenda: when, what, how it moved before; opens for the rest. */
export function EventRow({ event: e, why, onSetDate }: { event: CalendarEvent; why?: string; onSetDate?: () => void }) {
  const [open, setOpen] = useState(false)
  const id = useId()
  const moved = movesText(e)
  const liquidates = Boolean(e.liquidation?.held && dangerText(e)?.past) // red is for a position the reader has
  const sure = certaintyText(e)
  const time = eventTime(e)
  return (
    <li className={cx('border-l-2', e.mine ? 'border-l-accent' : 'border-l-transparent')}>
      <button type="button" aria-expanded={open} aria-controls={id} onClick={() => setOpen(!open)}
        className="flex min-h-14 w-full items-start gap-3 px-3 py-3 text-left transition-colors hover:bg-surface-2/60 sm:px-4">
        {e.symbol ? <AssetIcon symbol={e.symbol} name={e.name} size={28} /> : <span aria-hidden="true" className={cx('mt-1.5 ml-2 mr-2.5 size-2.5 shrink-0 rounded-full', e.major ? 'bg-accent' : 'border-2 border-muted/50')} />}
        <span className="min-w-0 flex-1">
          <span className="block text-[14.5px] leading-snug font-medium text-text">{e.title}</span>
          <span className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-[12.5px] text-muted">
            <span className="font-mono tabular-nums">{time || (e.kind === 'earnings' || e.kind === 'macro' ? 'Hour not known' : 'All day')}</span>
            {sure && <Badge tone={e.certainty === 'estimated' ? 'accent' : 'outline'} className="normal-case tracking-normal">{sure}</Badge>}
            {e.major && <Badge tone="outline">Moves everything</Badge>}
          </span>
          {moved && <span className={cx('mt-1 block text-[12.5px] leading-snug', liquidates ? 'text-down' : 'text-muted')}>{moved}{liquidates && ', further than your liquidation'}</span>}
        </span>
        <span className="sr-only">{KIND[e.kind]}</span>
        <IconChevron size={16} className={cx('mt-1.5 shrink-0 text-muted transition-transform duration-150', open ? '-rotate-90' : 'rotate-90')} />
      </button>
      {open && <div id={id} className="animate-fade-up px-3 pb-4 sm:pr-4 sm:pl-14"><EventDetails event={e} why={why} onSetDate={onSetDate} /></div>}
    </li>
  )
}
