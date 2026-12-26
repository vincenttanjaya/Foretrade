import { useEffect, useEffectEvent } from 'react'

const REFRESH = 'foretrade:refresh'

/** Runs every poll on screen now: the reader asked for fresh numbers. */
export const refreshPolls = () => window.dispatchEvent(new Event(REFRESH))

/**
 * Runs `fn` now (even in a hidden tab, so a page reloaded in the background still has data), then
 * every `ms` while the tab is visible, and again as soon as the tab becomes visible or refreshPolls() asks.
 * Pass `enabled = false` to pause (e.g. once a forecast stops running). A new `restartKey` runs `fn` at once and
 * restarts the interval (e.g. a poll whose request changed).
 */
export function usePoll(fn: () => unknown, ms: number, enabled = true, restartKey?: string | number) {
  const run = useEffectEvent(() => {
    fn()
  })
  useEffect(() => {
    if (!enabled) return
    run()
    const tick = () => {
      if (!document.hidden) run()
    }
    const timer = setInterval(tick, ms)
    document.addEventListener('visibilitychange', tick)
    window.addEventListener(REFRESH, tick)
    return () => {
      clearInterval(timer)
      document.removeEventListener('visibilitychange', tick)
      window.removeEventListener(REFRESH, tick)
    }
  }, [ms, enabled, restartKey])
}
