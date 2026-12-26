import { useCallback, useRef } from 'react'
import { useSearchParams } from 'react-router'

/**
 * A page's filters in its address, and a way to change some of them ('' removes one). The router renders a new address
 * in a transition and hands useSearchParams' setter the one last rendered, so of two quick changes, or of a pick made
 * while a typed search still waits, the first would be lost. Here each builds on the last one made.
 */
export function useQuery(): [URLSearchParams, (change: Record<string, string>) => void] {
  const [params, setParams] = useSearchParams()
  const intended = useRef(params)
  const seen = useRef(params)
  if (seen.current !== params) seen.current = intended.current = params
  const write = useRef(setParams)
  write.current = setParams
  const set = useCallback((change: Record<string, string>) => {
    const next = new URLSearchParams(intended.current)
    for (const [k, v] of Object.entries(change)) v ? next.set(k, v) : next.delete(k)
    intended.current = next
    write.current(next, { replace: true })
  }, [])
  return [params, set]
}
