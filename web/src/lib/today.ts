// Client and types of the Today page (contract "Today"). Everything here is measured by the server.
import { get } from './api'

export type TodayKey = 'now' | 'happened' | 'coming' | 'ideas'
export type TodayAction = { label: string; to: string }

export type TodayItem = {
  key: string
  kind: string
  level: 'danger' | 'careful' | 'info'
  account: 'real' | 'paper' | ''
  symbol: string // '' = none, or one Foretrade has no page for
  text: string
  detail: string
  value: string
  at: string | null // when it happened, or will
  action: TodayAction | null
}

export type MarketHours = { venue: string; open: boolean; dayOff: boolean; changesAt: string | null }

export type TodaySection = {
  key: TodayKey
  at: string
  items: TodayItem[] // ranked
  more: number
  checked: string[]
  skipped: string[] // sources that could not be read
  notes: { text: string; action: TodayAction | null }[]
  markets: MarketHours[]
}

export const today = {
  section: (key: TodayKey) => get<{ section: TodaySection }>(`/api/today/${key}`).then((r) => r.section),
}

/** "a", "a and b", "a, b and c" */
export const listed = (names: string[]) => (names.length < 2 ? names.join('') : `${names.slice(0, -1).join(', ')} and ${names.at(-1)}`)

const CITY: Record<string, string> = { NYSE: 'New York', TSE: 'Tokyo', KRX: 'Seoul', HKEX: 'Hong Kong', TWSE: 'Taipei' }
export const city = (venue: string) => CITY[venue] ?? venue

/** "10:30 PM", "tomorrow 9:00 AM", "Mon 9:30 AM", "Jan 4": when something comes, on the user's own clock. */
export function when(iso: string, now = new Date()) {
  const d = new Date(iso)
  const time = d.toLocaleTimeString('en-US', { hour: 'numeric', minute: '2-digit' })
  const days = Math.round((new Date(d).setHours(0, 0, 0, 0) - new Date(now).setHours(0, 0, 0, 0)) / 86_400_000)
  if (days <= 0) return time
  if (days === 1) return `tomorrow ${time}`
  if (days < 7) return `${d.toLocaleDateString('en-US', { weekday: 'short' })} ${time}`
  return d.toLocaleDateString('en-US', { month: 'short', day: 'numeric' })
}
