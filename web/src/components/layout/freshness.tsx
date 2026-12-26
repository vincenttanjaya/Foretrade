// Fresh numbers in an app that stays open for days: a pull at the top of a page refreshes it, a page left for long
// starts over when the app comes back, and a strip says so whenever the prices on screen are old.
import { useCallback, useEffect, useEffectEvent, useRef, useState, type RefObject } from 'react'
import { useAssetsIfAny } from '../../lib/assets'
import { cx } from '../../lib/cx'
import { refreshPolls } from '../../lib/usePoll'
import { IconArrowRight } from '../ui/icons'
import { Spinner } from '../ui/Spinner'

const AWAY_MS = 30 * 60_000
const OLD_MS = 45_000 // prices are read every 10 s
const PULL_PX = 64

/**
 * `visit` counts the starts of the page on screen: used as its key, a new number reads everything on it again.
 * It goes up on refresh() and when the app comes back after half an hour, unless something was typed on the page.
 */
export function useVisits(pathname: string) {
  const [visit, setVisit] = useState(0)
  const typed = useRef(false)
  const refresh = useCallback(() => {
    typed.current = false
    refreshPolls()
    setVisit((n) => n + 1)
  }, [])

  useEffect(() => {
    typed.current = false
  }, [pathname])
  const back = useEffectEvent((away: number) => {
    // The agent's page is a conversation: it keeps itself up to date, and an answer may be running.
    if (away >= AWAY_MS && !typed.current && !isChat(pathname) && !document.querySelector('dialog[open]')) refresh()
  })
  useEffect(() => {
    let left = document.hidden ? Date.now() : 0
    const turn = () => {
      if (document.hidden) left = Date.now()
      else if (left) back(Date.now() - left)
    }
    const type = () => void (typed.current = true)
    document.addEventListener('visibilitychange', turn)
    document.addEventListener('input', type)
    return () => {
      document.removeEventListener('visibilitychange', turn)
      document.removeEventListener('input', type)
    }
  }, [])
  return { visit, refresh }
}

const isChat = (pathname: string) => pathname === '/' || pathname.startsWith('/chat')

/** Under the top bar while the prices on screen are older than they should be: how old, and a way to try again. */
export function OldPrices({ onRefresh }: { onRefresh: () => void }) {
  const readAt = useAssetsIfAny()?.readAt ?? null
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const tick = () => void (document.hidden || setNow(Date.now()))
    const timer = setInterval(tick, 5_000)
    document.addEventListener('visibilitychange', tick)
    return () => {
      clearInterval(timer)
      document.removeEventListener('visibilitychange', tick)
    }
  }, [])
  const age = readAt == null ? 0 : now - readAt
  if (age < OLD_MS) return null
  return (
    <div role="status" className="absolute inset-x-0 top-0 z-30 flex min-h-11 items-center justify-between gap-3 border-b border-accent/40 bg-accent-soft px-4 text-[13px] text-accent-ink md:px-6 print:hidden">
      <span>Prices are {ageText(age)} old. Reading new ones…</span>
      <button type="button" onClick={onRefresh} className="tap shrink-0 font-semibold underline underline-offset-4">
        Try now
      </button>
    </div>
  )
}

const ageText = (ms: number) => (ms < 90_000 ? 'a minute' : ms < 90 * 60_000 ? `${Math.round(ms / 60_000)} min` : ms < 36 * 3600_000 ? `${Math.round(ms / 3600_000)} h` : `${Math.round(ms / 86400_000)} days`)

/** A finger pulls the page down from its top: the app installed on a phone has no reload button. */
export function PullToRefresh({ page, pathname, onRefresh }: { page: RefObject<HTMLElement | null>; pathname: string; onRefresh: () => void }) {
  const [pull, setPull] = useState(0)
  const [busy, setBusy] = useState(false)
  const run = useEffectEvent(() => {
    onRefresh()
    setBusy(true)
    setTimeout(() => setBusy(false), 700) // long enough to be seen
  })
  const off = isChat(pathname)
  useEffect(() => {
    const el = page.current
    if (!el || off) return
    let from: { x: number; y: number } | null = null
    let far = 0
    const start = (e: TouchEvent) => {
      far = 0
      const at = e.target as Element
      // A chart, a slider, a field and a list that is scrolled itself keep their own gestures.
      from = e.touches.length === 1 && el.scrollTop <= 0 && !at.closest('canvas, input, textarea, select, [data-no-pull]') && !scrolledInside(at, el) ? { x: e.touches[0]!.clientX, y: e.touches[0]!.clientY } : null
    }
    const move = (e: TouchEvent) => {
      if (!from) return
      const dx = e.touches[0]!.clientX - from.x
      const dy = e.touches[0]!.clientY - from.y
      if (!far && (dy < 8 || Math.abs(dx) > dy)) {
        if (dy < 0 || Math.abs(dx) > 8) from = null // a scroll or a swipe, not a pull
        return
      }
      if (e.cancelable) e.preventDefault()
      far = Math.min(96, Math.max(1, dy * 0.5))
      setPull(far)
    }
    const end = () => {
      if (far >= PULL_PX) run()
      from = null
      far = 0
      setPull(0)
    }
    el.addEventListener('touchstart', start, { passive: true })
    el.addEventListener('touchmove', move, { passive: false })
    el.addEventListener('touchend', end)
    el.addEventListener('touchcancel', end)
    return () => {
      el.removeEventListener('touchstart', start)
      el.removeEventListener('touchmove', move)
      el.removeEventListener('touchend', end)
      el.removeEventListener('touchcancel', end)
    }
  }, [page, off])

  if (!pull && !busy) return null
  return (
    <div role="status" aria-label={busy ? 'Refreshing' : undefined} className="pointer-events-none absolute inset-x-0 top-0 z-20 flex justify-center" style={{ transform: `translateY(${busy ? 16 : pull - 40}px)` }}>
      <span className="grid size-10 place-items-center rounded-full border border-border bg-surface text-accent-ink shadow-md">
        {busy ? <Spinner className="size-4" /> : <IconArrowRight size={18} className={cx('transition-transform', pull >= PULL_PX ? '-rotate-90' : 'rotate-90')} />}
      </span>
    </div>
  )
}

function scrolledInside(at: Element, page: Element) {
  for (let el: Element | null = at; el && el !== page; el = el.parentElement) if (el.scrollTop > 0) return true
  return false
}
