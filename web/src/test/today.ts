// A busy day of the Today page (contract "Today"), for the component tests and the e2e mock. Times are around `now`.
import type { TodayItem, TodayKey, TodaySection } from '../lib/today'

const base: TodayItem = { key: '', kind: 'alert', level: 'info', account: '', symbol: '', text: '', detail: '', value: '', at: null, action: null }
const LIVE = { label: 'Open My trades', to: '/live' }

export function todaySections(now = Date.now()): Record<TodayKey, TodaySection> {
  const at = (hours: number) => new Date(now + hours * 3_600_000).toISOString()
  const section = (key: TodayKey, items: Partial<TodayItem>[], rest: Partial<TodaySection> = {}): TodaySection => ({
    key, at: at(0), items: items.map((i, n) => ({ ...base, key: `${key}:${n}`, ...i })), more: 0, checked: [], skipped: [], notes: [], markets: [], ...rest,
  })
  return {
    now: section(
      'now',
      [
        { kind: 'liquidation', level: 'danger', account: 'real', symbol: 'SMSN', text: 'SMSN long 20×: a 4.5% fall liquidates it.', detail: 'Liquidation at $59.70. No stop is set.', value: '4.5%', action: LIVE },
        { kind: 'stop', level: 'careful', account: 'real', symbol: 'TSLA', text: 'TSLA short 10×: liquidation comes before the stop.', detail: 'The stop at $470.00 is beyond the liquidation at $455.20, 14% away, so it cannot save the position.', value: '14%', action: LIVE },
        { kind: 'rule', level: 'careful', account: 'real', text: 'Your real account breaks 2 of your rules.', detail: 'No stop on SMSN. 6 open positions, your limit is 5.', action: { label: 'Open My rules', to: '/account/rules' } },
        { kind: 'rule', level: 'careful', account: 'paper', text: "$220.00 left before today's loss limit.", detail: 'Down $780.00 of the $1,000 you allow.', value: '78%', at: at(6), action: { label: 'Open My rules', to: '/account/rules' } },
        { kind: 'alert', symbol: 'NVDA', text: 'NVDA fell below $175.00', detail: 'Now $174.80 · the breakout level (3 times in a day)', at: at(-2), action: { label: 'Look at NVDA', to: '/trade/NVDA' } },
        { kind: 'script_alert', symbol: 'BTC', text: 'Sell signal · BTC', detail: 'SuperTrend 1h on OpenMarket', at: at(-5), action: { label: 'Look at BTC', to: '/trade/BTC' } },
      ],
      { checked: ['4 real positions', '2 paper positions', '3 rules', 'your alerts of the last day'] },
    ),
    happened: section(
      'happened',
      [
        { kind: 'result', account: 'real', text: 'Your 4 real positions are down $1,969.90.', detail: "Not closed yet, before fees. At today's rates funding costs about $9.80 a day.", value: '−$1,969.90', action: LIVE },
        { kind: 'result', account: 'paper', text: 'Your paper account is down $780.00 today.', detail: 'That is 0.8% of its value when your day began, open positions included.', value: '−$780.00', action: { label: 'Open the paper account', to: '/account' } },
        { kind: 'stop_loss', account: 'paper', symbol: 'ETH', text: 'Stop loss hit · ETH', detail: 'Sold 2 ETH at $3,810.00 · realized −$96.40', at: at(-3), action: { label: 'Open', to: '/account' } },
        { kind: 'forecast_resolved', text: 'Forecast resolved · Yes', detail: 'Will NVDA close above $170 on December 24?', at: at(-14), action: { label: 'Open', to: '/forecasts' } },
        { kind: 'brief', text: 'Chip stocks slide as memory prices ease', detail: 'Seoul and Tokyo closed lower in thin holiday trade, led by memory makers.', at: at(-9), action: { label: 'Read the brief', to: '/news' } },
      ],
      { more: 2 },
    ),
    coming: section(
      'coming',
      [
        { kind: 'earnings', symbol: 'NVDA', level: 'careful', text: 'Nvidia (NVDA) reports after the market closes', detail: 'One of its last 8 reports moved it by 16.4%. Your real long is liquidated 12.0% away.', at: at(38), action: { label: 'Open the calendar', to: '/calendar' } },
        { kind: 'macro', text: 'US jobs report', at: at(30), action: { label: 'Open the calendar', to: '/calendar' } },
        { kind: 'alert_near', symbol: 'TSM', text: 'TSM is 1.4% from your alert at $240.00.', value: '1.4%', action: { label: 'Look at TSM', to: '/trade/TSM' } },
        { kind: 'schedule', symbol: 'BTC', text: 'Your scheduled brief on BTC arrives.', at: at(9), action: { label: 'Open Automations', to: '/automations' } },
        { kind: 'forecast', text: 'Your forecast is decided: Will Samsung Electronics report over ₩20tn of operating profit?', at: at(60), action: { label: 'Open the forecast', to: '/forecasts' } },
      ],
      {
        markets: [
          { venue: 'NYSE', open: false, dayOff: true, changesAt: at(62) },
          { venue: 'TSE', open: true, dayOff: false, changesAt: at(3) },
          { venue: 'KRX', open: false, dayOff: true, changesAt: at(56) },
          { venue: 'HKEX', open: false, dayOff: true, changesAt: at(57) },
          { venue: 'TWSE', open: false, dayOff: false, changesAt: at(15) },
        ],
      },
    ),
    ideas: section('ideas', [
      { kind: 'idea', symbol: 'NVO', text: 'Novo Nordisk', detail: 'P/E 12.3, usually 28 · 41% below its 52-week high · earnings up 9% in a year', value: 'Fits', action: { label: 'Read the case', to: '/ideas/NVO' } },
      { kind: 'idea', symbol: 'TSM', text: 'Taiwan Semiconductor', detail: 'P/E 19.8, usually 22 · 18% below its 52-week high · 2 warnings', value: 'Fits, with warnings', action: { label: 'Read the case', to: '/ideas/TSM' } },
    ]),
  }
}

/** A day with nothing in it, for a user who follows no real account. */
export function quietSections(now = Date.now()): Record<TodayKey, TodaySection> {
  const busy = todaySections(now)
  const empty = (key: TodayKey): TodaySection => ({ ...busy[key], items: [], more: 0, checked: [] })
  return {
    now: {
      ...empty('now'),
      checked: ['2 paper positions', 'your alerts of the last day'],
      notes: [{ text: 'Only your paper account is checked here. Add your real trades to have them checked too.', action: { label: 'Add real trades', to: '/live' } }],
    },
    happened: empty('happened'),
    coming: empty('coming'),
    ideas: empty('ideas'),
  }
}
