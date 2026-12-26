// One of each desk card, as the API sends it. The unit tests and the browser tests' mock share them.
import type { CloseCardData, ExitsCardData, HoldPlanCardData, NoteCardData, RuleCardData, WatchCardData } from '../lib/deskCards'
import type { Rule, RuleKey } from '../lib/plan'

export const rule = (key: RuleKey, mode: Rule['mode'], value: number): Rule => ({ key, mode, value, unit: 'pct', losses: 0 })

export const holdPlan = (over: Partial<HoldPlanCardData> = {}): HoldPlanCardData => ({
  symbol: 'NVDA', side: 'long', days: 60, money: 1000, leverage: 20, exposure: null, mode: 'isolated', target: null, wrong: null, price: 180, priceLive: true,
  answer: 'Not like this. In the past, 78% of 60-day holds at 20× were liquidated on the way.', known: true, liquidatedPct: 78, lowPct: 66, highPct: 87, separate: 41, thin: false, safeLeverage: 2.6,
  ticket: { notional: 2600, leverage: 3, stop: 118, take: null }, ...over,
})

export const exitsCard = (over: Partial<ExitsCardData> = {}): ExitsCardData => ({
  symbol: 'ETH', side: 'long', qty: 2, markPrice: 3000, avgPrice: 2900,
  current: { stopLoss: 2700, takeProfit: null, exits: null },
  after: {
    stopLoss: 2850, takeProfit: null,
    exits: {
      targets: [{ n: 1, price: 3300, sharePct: 50, qty: 1, pnl: 396.7, filledAt: null, fillPrice: null }], breakEven: null,
      trail: { pct: 5, atr: 0, interval: '', distance: 150, armPct: 6, armPrice: 3074, best: null, armed: false }, stopKind: 'fixed',
    },
  },
  plan: { targets: [{ price: 3300, sharePct: 50 }], trail: { pct: 5, armPct: 6 } }, set: { stopLoss: 2850 },
  rationale: 'Bank half at 3,300 and let the rest run behind a trail.', ...over,
})

export const closeCard = (over: Partial<CloseCardData> = {}): CloseCardData => ({
  proposalId: '33333333-0000-4000-8000-000000000001', symbol: 'ETH', side: 'long', qty: 2, pct: 50, markPrice: 3000, value: 3000, pnl: 97,
  rationale: 'Takes half the risk off before the report.', status: 'open', trade: null, ...over,
})

export const watchCard = (over: Partial<WatchCardData> = {}): WatchCardData => ({
  listId: 'default', listName: 'Watchlist', symbol: 'NVDA', name: 'NVIDIA', note: 'Wait for a pullback', target: 160, currency: 'USD', listed: false, was: { listed: false, note: '', target: null }, ...over,
})

export const ruleCard = (over: Partial<RuleCardData> = {}): RuleCardData => ({
  key: 'riskPerTrade', current: null, asked: over.current ?? null, proposed: rule('riskPerTrade', 'stop', 1), waitsTo: null, rationale: 'Your three largest losses each cost over 2% of the account.', ...over,
})

export const noteCard = (over: Partial<NoteCardData> = {}): NoteCardData => ({
  tradeId: 'p_11111111-0000-4000-8000-000000000001', account: 'paper', symbol: 'ETH', side: 'long', openedAt: '2026-12-14T09:00:00Z', pnl: 120,
  before: { text: '', rating: '', mistakes: [] }, patch: { text: 'Bought the breakout late.', rating: 'ok', mistakes: ['chased'] }, added: 'Bought the breakout late.', ...over,
})
