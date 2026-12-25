// The leveraged half of POST /api/strategies/backtest for the mock API (contract "Leveraged backtests"): the plain
// result's curve stretched by the leverage, with liquidations that start where a real run's do. The sentences are the API's.
import type { LeverageLevel, PerpBacktest, PerpOptions } from '../src/lib/perpBacktest'
import type { BacktestResult, StrategySpec } from '../src/lib/types'

const MAX = 20
const round = (x: number) => Math.round(x * 100) / 100
const signed = (x: number) => (x >= 0 ? '+' : '-') + Math.abs(x).toFixed(1) + '%'

export function leveraged(spec: StrategySpec, o: PerpOptions, plain: BacktestResult, refuse: (message: string) => Error): PerpBacktest {
  if (!Number.isInteger(o.leverage) || o.leverage < 1 || o.leverage > 200) throw refuse('leverage must be a whole number from 1 to 200.')
  if (o.marginPct != null && !(o.marginPct >= 1 && o.marginPct <= 100)) throw refuse('marginPct must be 1 to 100.')
  const at = Math.min(o.leverage, MAX)
  const { metrics, equity, benchmark, trades } = plain
  const marginPct = o.marginPct ?? spec.positionPct
  const share = marginPct / 100
  const level = (l: number): LeverageLevel => {
    if (l > MAX) return { leverage: l, allowed: false, totalReturnPct: 0, worstDrawdownPct: 0, liquidations: 0, trades: 0, fundingPct: 0, feesPct: 0, holdReturnPct: 0, holdLiquidated: false }
    const holdLiquidated = l >= 5
    return {
      leverage: l,
      allowed: true,
      totalReturnPct: round(Math.max(metrics.totalReturnPct * l * share * (1 - l / 9), -99.4)),
      worstDrawdownPct: round(Math.min(metrics.maxDrawdownPct * l * share * 1.1, 99.6)),
      liquidations: l < 8 ? 0 : Math.round(l / 5),
      trades: metrics.trades,
      fundingPct: round(-0.6 * l * share),
      feesPct: round(1.1 * l * share),
      holdReturnPct: holdLiquidated ? -97.2 : round(metrics.buyHoldReturnPct * l),
      holdLiquidated,
    }
  }
  const levels = [...new Set([1, 3, 5, 10, 20, at])].sort((a, b) => a - b).map(level)
  const one = levels[0]
  const now = levels.find((l) => l.leverage === at)!
  const end = equity.at(-1)!.v - 100
  const curve = equity.map((p, i) => ({ t: p.t, v: round(100 + (end ? ((p.v - 100) / end) * now.totalReturnPct : (now.totalReturnPct * i) / (equity.length - 1))) }))
  const move = round((100 / at) * 0.6)
  const account = o.accountUsd ?? 10_000

  const read = [
    now.liquidations
      ? `At ${at}×, ${now.liquidations} of ${metrics.trades} trades were liquidated and the account ended at ${signed(now.totalReturnPct)}.`
      : `At ${at}× the account ended at ${signed(now.totalReturnPct)}.`,
  ]
  const hold = `buying ${spec.symbol} and holding it without leverage`
  if (at === 1) read.push(`Over the same time ${hold} made ${signed(metrics.buyHoldReturnPct)}.`)
  else read.push(`The same trades at 1× ended at ${signed(one.totalReturnPct)}, and ${hold} at ${signed(metrics.buyHoldReturnPct)}.`)
  if (now.totalReturnPct < one.totalReturnPct) read.push(`Leverage made it worse: the extra borrowing at ${at}× cost more than it earned.`)
  if (at > 1) {
    const beyond = spec.stopLossPct && spec.stopLossPct >= move ? `, so the ${spec.stopLossPct}% stop never gets its turn` : ''
    read.push(`A move of about ${move.toFixed(1)}% against a new position liquidates it${beyond}.`)
  }
  if (metrics.trades < 30) read.push(`That is ${metrics.trades} trades: too few to expect the same again.`)

  return {
    metrics: { ...metrics, totalReturnPct: now.totalReturnPct, maxDrawdownPct: now.worstDrawdownPct },
    equity: curve,
    benchmark,
    trades: trades.map((t, i) => ({ ...t, equityPct: round(t.pnlPct * at * share), reason: i === 0 && now.liquidations ? 'liquidation' : t.reason })),
    perp: {
      leverage: at,
      maxLeverage: MAX,
      marginPct,
      mode: o.mode ?? 'isolated',
      feePct: o.feePct ?? 0.032,
      slippageBps: o.slippageBps ?? 2,
      accountUsd: account,
      venue: 'PopDEX',
      termsListed: true,
      termsAsOf: '2026-11-20',
      liquidationMovePct: at === 1 ? 0 : move,
      liquidations: now.liquidations,
      fundingPct: now.fundingPct,
      feesPct: now.feesPct,
      worstDrawdownPct: now.worstDrawdownPct,
      endUsd: round(account * (1 + now.totalReturnPct / 100)),
      funding: { settledPct: 62, sources: ['PopDEX', 'Hyperliquid'], assumedRatePct: o.fundingPct ?? 0.011, assumedFrom: o.fundingPct == null ? 'average' : 'yours' },
      levels,
      read,
      notes: [
        `Margin: PopDEX's terms for ${spec.symbol} of 2026-11-20. Another exchange, Binance included, can ask for more or less.`,
        `Each trade posts ${marginPct}% of the account as margin, starting from $${account.toLocaleString('en-US')}. A bigger account gets less leverage on the part of a position above the first margin tier.`,
        "Liquidation is read from each bar's low (a short's high), before a target of the same bar. The position is closed at that price, or at the open after a gap, with slippage and the fee. What is left stays in the account; an exchange can keep it.",
        'Funding: for 62% of the hours the rates PopDEX and Hyperliquid settled; the rest is assumed at the average of the settled ones, 0.011% per 8 hours.',
      ],
    },
  }
}
