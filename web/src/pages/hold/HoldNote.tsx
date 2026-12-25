import { IconHistory, IconX } from '../../components/ui/icons'

/** The paper ticket's banner when a holding plan filled it in, and why there may be a stop the user never typed. */
export function HoldNote({ stop, onClose }: { stop: boolean; onClose: () => void }) {
  return (
    <div className="flex items-start gap-2 rounded-lg bg-accent-soft py-1.5 pr-1.5 pl-3 text-[12.5px] leading-snug text-accent-ink">
      <IconHistory size={14} className="mt-1 shrink-0" />
      <p className="min-w-0 flex-1 py-0.5">
        Pre-filled from your holding plan.{stop && ' The stop is where the plan ends: its own stop, or the price that liquidates it on isolated margin.'}
      </p>
      <button
        type="button"
        onClick={onClose}
        aria-label="Treat as a manual order"
        title="Treat as a manual order"
        className="-my-1.5 -mr-1.5 grid size-11 shrink-0 place-items-center rounded-md transition-colors hover:bg-accent/15"
      >
        <IconX size={13} />
      </button>
    </div>
  )
}
