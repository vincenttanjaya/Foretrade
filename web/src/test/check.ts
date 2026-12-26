// A checked backtest for tests and the mock API: better than most random dates, with one weak spot.
import type { StrategyCheck } from '../lib/check'

const at = (day: number) => 1_780_000_000 + day * 86_400

export const strategyCheck = (over: Partial<StrategyCheck> = {}): StrategyCheck => ({
  startT: at(0),
  endT: at(166),
  bars: 1000,
  trades: 42,
  totalReturnPct: 24.5,
  buyHoldReturnPct: 12.1,
  leverage: 0,
  verdict: 'luck',
  headline: 'This result could be luck.',
  luck: {
    runs: 1000, betterThanPct: 71.3, medianPct: 8.2, lowPct: -19.6, highPct: 41.7, flag: true,
    read: 'It did better than 71% of the same trades taken at random dates: this could be luck.',
  },
  parts: {
    earlier: { startT: at(0), endT: at(116), totalReturnPct: 27.9, buyHoldReturnPct: 9.4, maxDrawdownPct: 9.8, trades: 30, perTradePct: 0.88 },
    later: { startT: at(117), endT: at(166), totalReturnPct: -2.7, buyHoldReturnPct: 2.5, maxDrawdownPct: 11.2, trades: 12, perTradePct: -0.2 },
    flag: true,
    read: '+27.9% in the earlier part, -2.7% in the later one: all of the gain is from the earlier part.',
  },
  best: { count: 2, withoutPct: 6.1, flag: false, read: 'Without its best 2 of 42 trades it ends at +6.1%.' },
  nearby: {
    rows: { label: 'EMA of 20 bars', values: [16, 18, 20, 22, 24], now: 20 },
    cols: { label: 'EMA of 50 bars', values: [40, 45, 50, 55, 60], now: 50 },
    cells: [
      [12.4, 9.1, 15.2, 8.8, 3.1],
      [14.9, 17.7, 19.3, 13.5, 7.2],
      [11.2, 18.4, 24.5, 16.1, 9.9],
      [4.4, 12.8, 14.7, 10.3, -1.8],
      [-3.6, 5.5, 8.1, 2.9, null],
    ].map((line) => line.map((returnPct) => ({ returnPct, trades: 42 }))),
    tried: 23, gained: 21, medianPct: 10.3, flag: false,
    read: 'With these settings moved by up to 20%, 21 of 23 versions made money; the middle one made +10.3% against +24.5%. It does not hang on the exact setting.',
  },
  costs: { returnPct: 18.8, flag: false, read: 'With fees and slippage doubled it ends at +18.8% instead of +24.5%.' },
  notes: [
    'Random entries: 1000 runs over the same bars, each with the same number of trades on the same sides, held as long as the rules held them, at random dates.',
    'Each version of the rules you try is another draw: after 20 tries, expect one to pass the luck check by luck.',
  ],
  ...over,
})
