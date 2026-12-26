// The app's map: every area once, in groups. The desktop rail, the phone's bottom bar and its "More" sheet are all drawn
// from it, and so is the page title. To add a page, add its line here and its route in App.tsx.
import type { ComponentType } from 'react'
import {
  IconAccount,
  IconAgent,
  IconBoard,
  IconBolt,
  IconCalendar,
  IconEye,
  IconForecast,
  IconHold,
  IconIdea,
  IconJournal,
  IconNews,
  IconPortfolio,
  IconRisk,
  IconPractice,
  IconRules,
  IconScreener,
  IconSignal,
  IconStrategy,
  IconToday,
  IconTrade,
} from '../ui/icons'

export type NavItem = {
  to: string
  label: string // at most 11 characters: it stands under an icon
  title: string // the top bar's and the browser tab's
  icon: ComponentType<{ size?: number }>
  at?: string[] // what it covers besides `to` and the paths below it
  /** Whose money the page is about. The top bar shows the paper badge and balance unless it is one of these. */
  money?: 'real' | 'both' | 'practice'
}

export const NAV: { group: string; items: NavItem[] }[] = [
  {
    group: 'Start',
    items: [
      { to: '/today', label: 'Today', title: 'Today', icon: IconToday, money: 'both' },
      { to: '/', label: 'Agent', title: 'Agent', icon: IconAgent, at: ['/chat'] },
    ],
  },
  {
    group: 'Trade',
    items: [
      { to: '/trade/BTC', label: 'Trade', title: 'Trade', icon: IconTrade, at: ['/trade'] },
      { to: '/board', label: 'Perps', title: 'Stock perps', icon: IconBoard, money: 'both' },
      { to: '/live', label: 'My trades', title: 'My trades', icon: IconEye, money: 'real' },
      { to: '/hold', label: 'Hold', title: 'Holding planner', icon: IconHold },
      { to: '/risk', label: 'Risk', title: 'Risk of everything together', icon: IconRisk, money: 'both' },
      { to: '/practice', label: 'Practice', title: 'Practice', icon: IconPractice, money: 'practice' },
    ],
  },
  {
    group: 'Research',
    items: [
      { to: '/ideas', label: 'Ideas', title: 'Conviction ideas', icon: IconIdea },
      { to: '/screener', label: 'Screener', title: 'Asia screener', icon: IconScreener },
      { to: '/news', label: 'News', title: 'Market wire', icon: IconNews },
      { to: '/calendar', label: 'Calendar', title: 'Calendar', icon: IconCalendar },
      { to: '/signals', label: 'Signals', title: 'Signals board (momentum screen)', icon: IconSignal },
      { to: '/forecasts', label: 'Forecasts', title: 'Forecast desk', icon: IconForecast },
    ],
  },
  {
    group: 'Automate',
    items: [
      { to: '/strategies', label: 'Strategies', title: 'Strategy studio', icon: IconStrategy },
      { to: '/automations', label: 'Automations', title: 'Automations', icon: IconBolt },
      { to: '/portfolios', label: 'Portfolios', title: 'AI portfolios', icon: IconPortfolio },
    ],
  },
  {
    group: 'Me',
    items: [
      { to: '/journal', label: 'Journal', title: 'Journal', icon: IconJournal, money: 'both' },
      { to: '/account/rules', label: 'My rules', title: 'My rules', icon: IconRules, money: 'both' },
      { to: '/account', label: 'Account', title: 'Paper account', icon: IconAccount },
    ],
  },
]

const ITEMS = NAV.flatMap((g) => g.items)

/** The phone's bottom bar, left to right. "More" stands after them and opens everything. Five fit; six do not. The agent
 * chat stands at the top of every page instead. */
export const TABS = ['/today', '/trade/BTC', '/ideas', '/live'].map((to) => ITEMS.find((i) => i.to === to)!)

/** The area a path belongs to: the one with the longest path above it ("/account/rules" is My rules, not Account). */
export function navItem(pathname: string): NavItem | undefined {
  let best: NavItem | undefined
  let length = 0
  for (const item of ITEMS)
    for (const at of [item.to, ...(item.at ?? [])])
      if (at.length > length && (pathname === at || (at !== '/' && pathname.startsWith(`${at}/`)))) [best, length] = [item, at.length]
  return best
}
