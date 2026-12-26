// Newest-first lists read a page at a time: `nextCursor` of one page is the `before` of the next (trades, forecasts).
import { useEffect, useRef, useState } from 'react'
import { errorMessage } from './errors'

type Row = { id: string; createdAt: string }

/** The rows loaded so far, newest first, and the cursor of what follows them (null: nothing older). */
export type Paged<T> = { rows: T[]; next: string | null }

/**
 * The list after its newest page is read again: that page as it is now (a row it no longer holds is gone), then the
 * loaded rows older than it, so a refresh keeps every page the user opened.
 */
export function withNewest<T extends Row>(loaded: Paged<T> | null, first: Paged<T>): Paged<T> {
  const last = first.rows.at(-1)
  const fresh = new Set(first.rows.map((r) => r.id))
  // The page is the whole history, or shares no row with the loaded ones (a reset, or a page's worth of new rows):
  // what is loaded may no longer join on, so the list starts again from this page.
  if (!loaded || !last || !first.next || !loaded.rows.some((r) => fresh.has(r.id))) return first
  const end = Date.parse(last.createdAt)
  const older = loaded.rows.filter((r) => !fresh.has(r.id) && Date.parse(r.createdAt) <= end)
  return older.length ? { rows: [...first.rows, ...older], next: loaded.next } : first
}

/** The list with the page read at `cursor` appended; unchanged when the list started again meanwhile. */
export function withOlder<T extends Row>(loaded: Paged<T> | null, cursor: string, page: Paged<T>): Paged<T> | null {
  if (loaded?.next !== cursor) return loaded
  const have = new Set(loaded.rows.map((r) => r.id))
  return { rows: [...loaded.rows, ...page.rows.filter((r) => !have.has(r.id))], next: page.next }
}

/** Loads a paged list's next page on request. A failure keeps the rows and the cursor, so `load` again retries. */
export function useOlder<T extends Row>(
  list: Paged<T> | null,
  setList: (update: (loaded: Paged<T> | null) => Paged<T> | null) => void,
  read: (before: string, signal: AbortSignal) => Promise<Paged<T>>,
  fallback: string,
) {
  const [state, setState] = useState({ busy: false, error: '' })
  const active = useRef<AbortController | null>(null)
  useEffect(() => () => active.current?.abort(), [])

  const load = async () => {
    const cursor = list?.next
    if (!cursor || state.busy) return
    const ctrl = (active.current = new AbortController())
    setState({ busy: true, error: '' })
    try {
      const page = await read(cursor, ctrl.signal)
      if (ctrl.signal.aborted) return
      setList((loaded) => withOlder(loaded, cursor, page))
      setState({ busy: false, error: '' })
    } catch (err) {
      if (!ctrl.signal.aborted) setState({ busy: false, error: errorMessage(err, fallback) })
    }
  }
  return { ...state, more: !!list?.next, load }
}
