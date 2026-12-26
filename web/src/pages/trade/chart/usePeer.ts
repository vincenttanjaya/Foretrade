import { useEffect, useEffectEvent, useState } from 'react'
import { api } from '../../../lib/api'
import { errorMessage } from '../../../lib/errors'
import type { Candle, ChartInterval } from '../../../lib/types'
import { isQuoteFeed } from '../../strategies/quoteFeeds'

const PAGES = 12 // of 500 bars: as far back as one step looks for the peer's history
const valid = (cs: Candle[] | null | undefined) => (cs ?? []).filter((c) => c.t > 0 && Number.isFinite(c.c))
const join = (older: Candle[], newer: Candle[]) => [...older.filter((c) => !newer.length || c.t < newer[0].t), ...newer]

/**
 * The bars of the symbol a chart is compared with, in its own currency: back to `from` (the chart's first loaded bar) as
 * far as its history goes, and read again every minute while the page is visible.
 */
export function usePeer(symbol: string, interval: ChartInterval, from: number | null) {
  const key = `${symbol} ${interval}`
  const [read, setRead] = useState<{ key: string; bars: Candle[] | null; done?: boolean }>({ key, bars: null })
  const [error, setError] = useState('')
  const bars = symbol && read.key === key ? read.bars : null

  const load = useEffectEvent(async (signal: AbortSignal, latest: boolean) => {
    let have = bars ?? []
    let done = read.key === key && !!read.done
    const own = isQuoteFeed(symbol) ? 'original' : undefined // crypto and perps trade in USD, and the API takes 'original' for listed stocks only
    try {
      if (latest || !have.length) have = join(have, valid((await api.candles(symbol, interval, 500, signal, own)).candles))
      for (let i = 0; i < PAGES && from != null && have.length && have[0].t > from && !done; i++) {
        const older = join(valid((await api.candles(symbol, interval, 500, signal, own, have[0].t)).candles), have)
        done = older.length === have.length
        have = older
      }
      if (signal.aborted) return
      setRead({ key, bars: have, done })
      setError(have.length ? '' : `No candles for ${symbol} on this interval.`)
    } catch (err) {
      if (!signal.aborted) setError(errorMessage(err, `Could not load ${symbol}.`))
    }
  })

  useEffect(() => {
    setError('')
    if (!symbol) return
    const ctrl = new AbortController()
    void load(ctrl.signal, false)
    const timer = setInterval(() => {
      if (!document.hidden) void load(ctrl.signal, true)
    }, 60_000)
    return () => {
      ctrl.abort()
      clearInterval(timer)
    }
  }, [symbol, interval, from])

  return { bars, error }
}
