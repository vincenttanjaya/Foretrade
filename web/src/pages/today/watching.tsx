// The star that follows a market, and the dialog behind it. The trade page and Today share them through WatchProvider.
import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { useToast } from '../../components/toast'
import { Button } from '../../components/ui/Button'
import { IconStar } from '../../components/ui/icons'
import { Input, Label } from '../../components/ui/Input'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { usePoll } from '../../lib/usePoll'
import { FIRST, useWatch, watch, WatchContext, type Watchlist } from '../../lib/watch'

/** Reads the user's lists and keeps them for the stars, cards and dialog inside. */
export function WatchProvider({ children }: { children: ReactNode }) {
  const { toast } = useToast()
  const [lists, setLists] = useState<Watchlist[] | null>(null)
  const [editing, setEditing] = useState<string | null>(null)
  const changes = useRef(0) // a read that began before a change is older than what the change answered

  async function reload() {
    const before = changes.current
    try {
      const next = await watch.lists()
      if (before === changes.current) setLists(next)
    } catch {
      // What was read last stays. Before the first read there is no star: it could not say whether it is on.
    }
  }
  usePoll(reload, 5 * 60_000)

  const took = (list: Watchlist) => {
    changes.current++
    setLists((all) => (all?.some((l) => l.id === list.id) ? all.map((l) => (l.id === list.id ? list : l)) : [...(all ?? []), list]))
  }
  const gone = (id: string) => {
    changes.current++
    setLists((all) => all && all.filter((l) => l.id !== id))
  }
  async function add(symbol: string) {
    try {
      const list = await watch.put(FIRST, symbol)
      took(list)
      toast(`${symbol} is on your watchlist, on the Today page.`)
    } catch (err) {
      toast(errorMessage(err, `Could not add ${symbol}. Please try again.`), 'error')
    }
  }
  return (
    <WatchContext value={{ lists, add, edit: setEditing, took, gone, reload }}>
      {children}
      {editing && lists && <WatchDialog key={editing} symbol={editing} lists={lists} onClose={() => setEditing(null)} />}
    </WatchContext>
  )
}

/** Adds a market to the first list; once it is on one, opens its note, target and lists. Nothing until the lists are read. */
export function WatchStar({ symbol, className }: { symbol: string; className?: string }) {
  const w = useWatch()
  const [busy, setBusy] = useState(false)
  if (!w?.lists) return null
  const on = w.lists.some((l) => l.items.some((i) => i.symbol === symbol))
  return (
    <button
      type="button"
      aria-label={on ? `Watching ${symbol}. Change or stop` : `Watch ${symbol}`}
      aria-haspopup={on ? 'dialog' : undefined}
      disabled={busy}
      onClick={async () => {
        if (on) return w.edit(symbol)
        setBusy(true)
        await w.add(symbol)
        setBusy(false)
      }}
      className={cx('grid size-9 shrink-0 place-items-center rounded-full transition-colors hover:bg-surface-2 disabled:opacity-50 pointer-coarse:size-11', on ? 'text-accent-ink' : 'text-muted hover:text-text', className)}
    >
      <IconStar size={18} filled={on} />
    </button>
  )
}

function WatchDialog({ symbol, lists, onClose }: { symbol: string; lists: Watchlist[]; onClose: () => void }) {
  const w = useWatch()!
  const id = useId()
  const dialog = useRef<HTMLDialogElement>(null)
  const { toast } = useToast()
  const holds = (l: Watchlist) => l.items.find((i) => i.symbol === symbol)
  const [first] = useState(() => lists.map(holds).find(Boolean))
  const [note, setNote] = useState(first?.note ?? '')
  const [target, setTarget] = useState(first?.target != null ? String(first.target) : '')
  const [on, setOn] = useState(() => lists.filter(holds).map((l) => l.id))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const title = useRef<HTMLHeadingElement>(null)
  useEffect(() => {
    dialog.current?.showModal()
    title.current?.focus() // not a field: that would bring up a phone's keyboard before anything is read
  }, [])
  const close = () => dialog.current?.close()

  const clean = target.trim().replace(/,(?=\d{3}(\D|$))/g, '')
  const price = clean === '' ? null : Number(clean)
  const wrong = price != null && !(price > 0 && price <= 1e12)

  // One note and target for the market: they are written on every list it is on.
  async function apply(keep: string[]) {
    setBusy(true)
    setError('')
    try {
      for (const l of lists) {
        if (keep.includes(l.id)) w.took(await watch.put(l.id, symbol, { note: note.trim(), target: price }))
        else if (holds(l)) w.took(await watch.remove(l.id, symbol))
      }
      close()
      if (!keep.length) toast(`${symbol} is off your watchlist.`)
    } catch (err) {
      setError(errorMessage(err, 'Could not save this. Please try again.'))
      setBusy(false)
    }
  }
  function submit(e: FormEvent) {
    e.preventDefault()
    if (!busy && !wrong) void apply(on)
  }
  return (
    <dialog
      ref={dialog}
      aria-labelledby={`${id}-title`}
      onClose={onClose}
      onCancel={(e) => busy && e.preventDefault()}
      className="card m-auto w-[calc(100%-2rem)] max-w-md animate-fade-up p-6 text-text backdrop:bg-[rgb(15_27_45/0.45)]"
    >
      <form onSubmit={submit} className="space-y-4">
        <h2 ref={title} tabIndex={-1} id={`${id}-title`} className="font-display text-[20px] font-medium focus:outline-none">
          Watching {symbol}
        </h2>
        {lists.length > 1 && (
          <fieldset>
            <legend className="label mb-1">Lists</legend>
            {lists.map((l) => (
              <label key={l.id} className="flex min-h-11 items-center gap-3 text-sm">
                <input
                  type="checkbox"
                  className="size-4 accent-(--accent)"
                  checked={on.includes(l.id)}
                  onChange={(e) => setOn((ids) => (e.target.checked ? [...ids, l.id] : ids.filter((x) => x !== l.id)))}
                />
                <span className="min-w-0 truncate">{l.name}</span>
              </label>
            ))}
          </fieldset>
        )}
        <div>
          <Label htmlFor={`${id}-target`}>Target price{first && ` (${first.currency})`}, optional</Label>
          <Input id={`${id}-target`} inputMode="decimal" autoComplete="off" value={target} onChange={(e) => setTarget(e.target.value)} aria-invalid={wrong} aria-describedby={`${id}-about`} />
          <p id={`${id}-about`} className="mt-1.5 text-[12.5px] leading-relaxed text-muted">
            {wrong ? 'Enter a price above 0.' : 'The price you wait for. It is only shown here: set an alert on the trade page to be told.'}
          </p>
        </div>
        <div>
          <Label htmlFor={`${id}-note`}>Note, optional</Label>
          <Input id={`${id}-note`} maxLength={200} value={note} onChange={(e) => setNote(e.target.value)} placeholder="Why you watch it" />
        </div>
        {error && (
          <p role="alert" className="text-[13px] text-down">
            {error}
          </p>
        )}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <Button variant="ghost" className="min-h-11 text-down" disabled={busy} onClick={() => apply([])}>
            Stop watching
          </Button>
          <span className="flex gap-2">
            <Button variant="secondary" className="min-h-11" disabled={busy} onClick={close}>
              Cancel
            </Button>
            <Button type="submit" className="min-h-11" loading={busy} disabled={wrong}>
              Save
            </Button>
          </span>
        </div>
      </form>
    </dialog>
  )
}
