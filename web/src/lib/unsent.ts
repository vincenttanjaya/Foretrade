import { useEffect, useRef, useState } from 'react'
import { useLocation } from 'react-router'

/*
 * What someone was writing when the server ended their session. A session lasts 7 days however active it is and the
 * pages poll, so it can end mid-sentence; the text is back once the same person signs in again.
 * ponytail: in memory only (typed text and attached files); a reload, signing out or another account's sign-in drops it.
 */
const kept = new Map<string, unknown>()
let owner: string | null = null // whose text is held; null while signed in, or signed out by choice

/** The server answered 401 to `userId`'s session: pages that unmount now leave their text here. */
export function sessionExpired(userId: string) {
  kept.clear()
  owner = userId
}

export function sessionStarted(userId: string) {
  if (owner !== userId) kept.clear()
  owner = null
}

/** Keeps `value` for the next mount on `path`, if the session has just expired. An empty one never replaces what is kept. */
export function keepUnsent(path: string, name: string, value: unknown) {
  if (owner && value && !(Array.isArray(value) && !value.length)) kept.set(`${path} ${name}`, value)
}

/** `useState` for something the user writes: it survives an expired session, not a normal page change. */
export function useUnsent<T>(name: string, initial: T | (() => T)) {
  const { pathname } = useLocation()
  const key = `${pathname} ${name}`
  const [value, setValue] = useState<T>(() => (kept.has(key) ? (kept.get(key) as T) : initial instanceof Function ? initial() : initial))
  const latest = useRef({ pathname, value })
  latest.current = { pathname, value }
  useEffect(
    () => () => {
      if (owner) keepUnsent(latest.current.pathname, name, latest.current.value)
      else kept.delete(`${latest.current.pathname} ${name}`)
    },
    [name],
  )
  return [value, setValue] as const
}
