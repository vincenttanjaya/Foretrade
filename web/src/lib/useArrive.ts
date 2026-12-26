import { useEffect, type RefObject } from 'react'

const SETTLE_MS = 8000 // what stands above has loaded by then, or will not

/**
 * Brings the part of a page a link points at ("/account#notifications") to the top once it is there, and keeps it there
 * while what stands above it still loads and pushes it down. It lets go at the reader's first touch, wheel or key.
 */
export function useArrive(target: RefObject<HTMLElement | null>, arrived: boolean) {
  useEffect(() => {
    const el = target.current
    if (!arrived || !el) return
    const show = () => el.scrollIntoView?.({ block: 'start' })
    show()
    if (typeof ResizeObserver === 'undefined') return
    let page: HTMLElement = el
    while (page.parentElement && page.parentElement.id !== 'main' && page.parentElement !== document.body) page = page.parentElement
    const observer = new ResizeObserver(show)
    observer.observe(page)
    const stop = () => {
      observer.disconnect()
      clearTimeout(timer)
      for (const e of HANDS) removeEventListener(e, stop, true)
    }
    const timer = setTimeout(stop, SETTLE_MS)
    for (const e of HANDS) addEventListener(e, stop, { capture: true, passive: true })
    return stop
  }, [target, arrived])
}

const HANDS = ['wheel', 'touchstart', 'pointerdown', 'keydown'] as const
