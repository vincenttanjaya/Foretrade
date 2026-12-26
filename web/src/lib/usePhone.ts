import { useCallback, useSyncExternalStore } from 'react'

/** Whether a media query holds, for the few places that are another structure there and not another style. */
export function useMedia(query: string) {
  const subscribe = useCallback(
    (changed: () => void) => {
      const media = window.matchMedia?.(query)
      media?.addEventListener('change', changed)
      return () => media?.removeEventListener('change', changed)
    },
    [query],
  )
  return useSyncExternalStore(subscribe, () => window.matchMedia?.(query).matches ?? false)
}

/** True on a phone-sized screen: under Tailwind's md, as the bottom bar. */
export const usePhone = () => useMedia('(width < 48rem)')
