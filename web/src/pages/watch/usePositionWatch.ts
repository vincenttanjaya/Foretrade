import { useState } from 'react'
import { positionWatch, type WatchedPosition } from '../../lib/positionWatch'
import { usePoll } from '../../lib/usePoll'

const POLL_MS = 30_000
const KEEP_MS = 180_000 // an answer older than this no longer tells how a position stands

/** The watched positions; null while loading, on an API without the watch, and when it stopped answering. */
export function usePositionWatch() {
  const [data, setData] = useState<{ list: WatchedPosition[]; got: number } | null>(null)
  usePoll(
    () =>
      positionWatch.get().then(
        (w) => setData({ list: w.positions, got: Date.now() }),
        () => setData((d) => (d && Date.now() - d.got < KEEP_MS ? d : null)),
      ),
    POLL_MS,
  )
  const replace = (p: WatchedPosition) => setData((d) => d && { ...d, list: d.list.map((x) => (x.id === p.id ? p : x)) })
  return { list: data?.list ?? null, replace }
}
