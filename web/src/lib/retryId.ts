import { useMemo, useRef } from 'react'
import { ApiError } from './api'

/** A random v4 UUID. Not crypto.randomUUID: it is missing when the app is served over plain http, e.g. on a home network. */
export function uuid(): string {
  const b = crypto.getRandomValues(new Uint8Array(16))
  b[6] = (b[6] & 0x0f) | 0x40
  b[8] = (b[8] & 0x3f) | 0x80
  const hex = [...b].map((x) => x.toString(16).padStart(2, '0')).join('')
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
}

/** The server fills an id once: this is its answer to an order that already went through. */
export const alreadySent = (err: unknown) =>
  err instanceof ApiError && err.status === 409 && ['This proposal was already filled.', 'This alert was already set.', 'This entry was already placed.'].includes(err.message)

/**
 * Ids that make an order safe to send again. While the answer to an order never came (no connection, a server error), the
 * next one of the same `kind` carries the same id, so whichever of the two arrives second is refused, not filled again.
 */
export function useRetryId() {
  const last = useRef<{ kind: string; id: string } | null>(null)
  return useMemo(
    () => ({
      next(kind: string) {
        if (last.current?.kind !== kind) last.current = { kind, id: uuid() }
        return last.current.id
      },
      /** Call with the error, or nothing on success. */
      answered(err?: unknown) {
        if (!err || (err instanceof ApiError && err.status > 0 && err.status < 500)) last.current = null
      },
    }),
    [],
  )
}
