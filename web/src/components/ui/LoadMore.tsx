import { Button } from './Button'

/** The foot of a list read a page at a time: the next page, a failed one with its retry, then `end` once every page is in. */
export function LoadMore({ older, note, end }: {
  older: { more: boolean; busy: boolean; error: string; load: () => void }
  note?: string // beside the button, e.g. how many rows are loaded
  end?: string
}) {
  if (!older.more && !end) return null
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-t border-border px-5 py-3">
      {older.more && older.error ? (
        <p role="alert" className="min-w-0 text-[13px] text-down">{older.error}</p>
      ) : (
        <p role="status" className="min-w-0 text-[12.5px] text-muted">{older.more ? note : end}</p>
      )}
      {older.more && (
        <Button variant="secondary" size="sm" loading={older.busy} onClick={older.load}>
          {older.error ? 'Try again' : 'Load more'}
        </Button>
      )}
    </div>
  )
}
