// What a user set up on the chart (indicators, hidden levels), kept per account on this device.
import { useCallback, useState } from 'react'

export type Average = { on: boolean; type: 'SMA' | 'EMA'; length: number }
export type Prefs = {
  averages: [Average, Average]
  vwap: boolean
  bollinger: { on: boolean; length: number; width: number }
  rsi: { on: boolean; length: number }
  macd: { on: boolean; fast: number; slow: number; signal: number }
  atr: { on: boolean; length: number }
  hidden: string[] // level ids; an alert's stays here until 60 others follow it
  fills: boolean // the user's own entries and exits
}

export const DEFAULTS: Prefs = {
  averages: [
    { on: false, type: 'SMA', length: 20 },
    { on: false, type: 'SMA', length: 50 },
  ],
  vwap: false,
  bollinger: { on: false, length: 20, width: 2 },
  rsi: { on: false, length: 14 },
  macd: { on: false, fast: 12, slow: 26, signal: 9 },
  atr: { on: false, length: 14 },
  hidden: [],
  fills: true,
}

export const MAX_LENGTH = 400 // bars: the chart opens with 500
/** A typed length as a whole number of bars in range, or null. */
export const lengthOf = (text: string) => {
  const n = Number(text)
  return Number.isInteger(n) && n >= 1 && n <= MAX_LENGTH ? n : null
}

const length = (x: unknown, or: number) => lengthOf(String(x)) ?? or
const on = (x: unknown) => (x as { on?: unknown } | undefined)?.on === true

/** Stored settings, field by field: an older or damaged copy loses only the parts that don't read. */
export function readPrefs(raw: string | null): Prefs {
  let p: Partial<Prefs>
  try {
    p = (JSON.parse(raw ?? '{}') as Partial<Prefs> | null) ?? {}
  } catch {
    return DEFAULTS
  }
  const d = DEFAULTS
  const average = (i: 0 | 1): Average => {
    const a = p.averages?.[i]
    return { on: on(a), type: a?.type === 'EMA' ? 'EMA' : 'SMA', length: length(a?.length, d.averages[i].length) }
  }
  const width = Number(p.bollinger?.width)
  return {
    averages: [average(0), average(1)],
    vwap: p.vwap === true,
    bollinger: { on: on(p.bollinger), length: length(p.bollinger?.length, d.bollinger.length), width: width >= 0.5 && width <= 5 ? width : d.bollinger.width },
    rsi: { on: on(p.rsi), length: length(p.rsi?.length, d.rsi.length) },
    macd: { on: on(p.macd), fast: length(p.macd?.fast, d.macd.fast), slow: length(p.macd?.slow, d.macd.slow), signal: length(p.macd?.signal, d.macd.signal) },
    atr: { on: on(p.atr), length: length(p.atr?.length, d.atr.length) },
    hidden: Array.isArray(p.hidden) ? p.hidden.filter((x): x is string => typeof x === 'string').slice(-60) : [],
    fills: p.fills !== false,
  }
}

/** `user` null (no account around the chart): the settings last as long as the page. */
export function usePrefs(user: string | null) {
  const key = `chart:${user}`
  const [prefs, setPrefs] = useState<Prefs>(() => {
    try {
      return user ? readPrefs(localStorage.getItem(key)) : DEFAULTS
    } catch {
      return DEFAULTS // storage blocked
    }
  })
  const update = useCallback(
    (patch: Partial<Prefs>) =>
      setPrefs((old) => {
        const next = { ...old, ...patch }
        try {
          if (user) localStorage.setItem(key, JSON.stringify(next))
        } catch {
          // storage blocked or full: the settings still hold for this page
        }
        return next
      }),
    [user, key],
  )
  return [prefs, update] as const
}
