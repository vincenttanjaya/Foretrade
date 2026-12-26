import { useCallback, useEffect, useRef, useState } from 'react'
import { useToast } from '../../../components/toast'
import { ApiError } from '../../../lib/api'
import { chartnotes, type Drawing } from '../../../lib/chartnotes'
import { errorMessage } from '../../../lib/errors'

type Step = { id: string; before: Drawing | null; after: Drawing | null }
const swap = (list: Drawing[], id: string, d: Drawing | null) =>
  !d ? list.filter((x) => x.id !== id) : list.some((x) => x.id === id) ? list.map((x) => (x.id === id ? d : x)) : [...list, d]

/** The user's drawings on `symbol`: shown at once, saved behind, put back when the server refuses. Every change can be undone. */
export function useDrawings(symbol: string) {
  const { toast } = useToast()
  const [list, setList] = useState<Drawing[]>([])
  const [error, setError] = useState('')
  const [reload, setReload] = useState(0)
  const [past, setPast] = useState<Step[]>([])
  const queue = useRef<Promise<unknown>>(Promise.resolve()) // one write at a time, so two moves of a line land in order

  useEffect(() => {
    const ctrl = new AbortController()
    chartnotes.list(symbol, ctrl.signal).then(
      ({ drawings }) => {
        setList((l) => [...drawings, ...l.filter((x) => !drawings.some((d) => d.id === x.id))]) // one drawn while this was on its way stays
        setError('')
      },
      (err) => !ctrl.signal.aborted && setError(errorMessage(err, "Your drawings didn't load.")),
    )
    return () => ctrl.abort()
  }, [symbol, reload])

  const write = useCallback(
    (step: Step) => {
      const { id, before, after } = step
      setList((l) => swap(l, id, after))
      const sent = queue.current.then<unknown>(() => (after ? chartnotes.save(after) : chartnotes.remove(id)))
      queue.current = sent.catch((err) => {
        if (!after && err instanceof ApiError && err.status === 404) return // already gone, on another device
        setList((l) => ((l.find((x) => x.id === id) ?? null) === after ? swap(l, id, before) : l)) // unless changed again since
        setPast((p) => p.filter((s) => s !== step))
        toast(errorMessage(err, after ? "The drawing wasn't saved." : "The drawing wasn't deleted."), 'error')
      })
    },
    [toast],
  )

  const change = useCallback(
    (before: Drawing | null, after: Drawing | null) => {
      const step = { id: (after ?? before)!.id, before, after }
      setPast((p) => [...p.slice(-49), step])
      write(step)
    },
    [write],
  )
  const undo = useCallback(() => {
    const step = past.at(-1)
    if (!step) return
    setPast((p) => p.slice(0, -1))
    write({ id: step.id, before: step.after, after: step.before })
  }, [past, write])

  return { list, error, retry: () => setReload((n) => n + 1), change, undo, canUndo: past.length > 0 }
}
