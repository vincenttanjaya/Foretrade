// The holding planner's routes for the mock API (contract "Holding planner"). The curve is a logistic in the log of
// the leverage, close to what the real history of a large stock gives; everything else follows from it as in the API.
import type { HoldGroup, HoldOption, HoldOutcome, HoldPlan, HoldRung, HoldSide, HoldSurvival } from '../src/lib/hold'

type Asset = { symbol: string; name: string; price: number }
type On = (method: string, path: string, handler: (c: { q: URLSearchParams }) => unknown) => void

const FEE = 0.00032
const HOURLY = 0.0009 // % of the value an hour
const RUNGS = [1, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10, 12, 15, 20]
const round = (x: number) => Math.round(x * 100) / 100

/** The leverage half of the past holds were liquidated at. */
const middle = (days: number, down: boolean, side: HoldSide) => (down ? 7 : 8.6) * Math.sqrt(60 / days) * (side === 'short' ? 1.1 : 1)
const liquidated = (leverage: number, mid: number) => {
  const p = 100 / (1 + (mid / leverage) ** 2.5)
  return p < 2 ? 0 : round(p)
}
const separate = (n: number, days: number) => Math.max(Math.round(n / (days * 0.69)), 1)

function rung(leverage: number, mid: number, trials: number): HoldRung {
  const pct = liquidated(leverage, mid)
  const half = 196 * Math.sqrt(((pct / 100) * (1 - pct / 100)) / trials) + 200 / trials
  return { leverage, liquidatedPct: pct, lowPct: round(Math.max(pct - half, 0)), highPct: round(Math.min(pct + half, 100)), wonLaterPct: pct ? round(Math.min(pct * 0.6, 60)) : null }
}

function group(n: number, days: number, mid: number): HoldGroup {
  const trials = n ? separate(n, days) : 0
  if (!n) return { n: 0, separate: 0, thin: true, rungs: [], needs: [], worst: '' }
  const need = (survived: number) => (survived === 100 ? 1.12 : 1 / Math.min(mid * ((100 - survived) / survived) ** 0.4, 20))
  return {
    n,
    separate: trials,
    thin: trials < 10,
    rungs: RUNGS.map((l) => rung(l, mid, trials)),
    needs: [90, 95, 99, 100].map((s) => ({ survivedPct: s, collateralPct: round(need(s) * 100), leverage: Math.floor(10 / need(s)) / 10 })),
    worst: '2001-08-02',
  }
}

export function registerHold(on: On, assets: Asset[], refuse: (status: number, code: string, message: string) => Error) {
  const bad = (message: string) => refuse(400, 'bad_request', message)
  const others: Asset[] = [{ symbol: 'ADBE', name: 'Adobe Inc.', price: 209.3 }, { symbol: 'NEWCO', name: 'Newly Listed Inc.', price: 24 }]

  function survival(q: URLSearchParams): HoldSurvival {
    const symbol = (q.get('symbol') ?? '').toUpperCase()
    const asset = [...assets, ...others].find((a) => a.symbol === symbol)
    if (!asset) throw bad('Unknown symbol.')
    const days = Number(q.get('days') ?? 60)
    if (!Number.isInteger(days)) throw bad('days must be a whole number.')
    if (days < 1 || days > 365) throw bad('days must be from 1 to 365.')
    const side: HoldSide = q.get('side') === 'short' ? 'short' : 'long'
    const tradable = assets.includes(asset)
    const n = symbol === 'NEWCO' ? 0 : 10_127
    const downPct = Number(q.get('down') ?? 40)
    const few = Math.round(n * Math.max(0.55 - downPct / 100, 0.005))
    return {
      symbol, name: asset.name, side, days, tradable, price: asset.price, priceLive: tradable,
      downNowPct: 40.8, downPct,
      all: group(n, days, middle(days, false, side)),
      down: group(few, days, middle(days, true, side)),
      basis: n && separate(few, days) >= 10 && downPct <= 40.8 ? 'down' : 'all',
      history: { source: 'Yahoo Finance daily bars (NasdaqGS: ' + symbol + ')', currency: 'USD', from: '1986-08-13', to: '2026-12-24', sessions: n ? 10_170 : 15, nights: true, high52w: round(asset.price / 0.592) },
      terms: {
        venue: 'PopDEX', contract: tradable ? symbol + 'USDT' : '', asOf: '2026-12-22', maxLeverage: 20, feeRate: FEE, liquidationRate: 0,
        tiers: [{ upTo: 1_000_000, maxLeverage: 20, maintenanceRate: 0.03 }, { upTo: 10_000_000, maxLeverage: 10, maintenanceRate: 0.05 }], baseFunding: 0.00000625, fundingCap: 0.0028,
      },
      termsListed: tradable,
      funding: { source: 'PopDEX', nowPct: 0.00063, avgPct: HOURLY, highPct: 0.0017, hours: 720, assumed: !tradable },
      notes: [
        `Prices: Yahoo Finance daily bars (NasdaqGS: ${symbol}), 1986-08-13 to 2026-12-24, split-adjusted. Every day the exchange traded is one start, bought at its close and held ${days} days.`,
        'Perps also trade at night and on weekends, where the listing shows no price. Each day’s worst price is pushed a tenth of a normal day’s move further for that.',
        'The history is of a company that is still listed: the ones that failed are not in it. Dividends are not counted.',
      ],
    }
  }

  function plan(q: URLSearchParams): HoldPlan {
    const v = survival(q)
    const num = (k: string, or: number) => Number(q.get(k) ?? or)
    const [money, leverage, steps] = [num('money', 1000), Math.min(num('leverage', 20), 20), num('steps', 4)]
    const cross = q.get('mode') === 'cross'
    const exposure = num('exposure', money * leverage)
    const sign = v.side === 'long' ? 1 : -1
    const [target, given] = [q.has('target') ? num('target', 0) : null, q.has('wrong') ? num('wrong', 0) : null]
    if (exposure > money * leverage * 1.0001) throw bad(`$${exposure} at ${leverage}× needs more than the $${money} behind this idea.`)
    if (target != null && (target - v.price) * sign <= 0) throw bad(`The price that proves you right must be ${sign > 0 ? 'above' : 'below'} today's $${v.price}.`)
    if (given != null && (given - v.price) * sign >= 0) throw bad(`The price that proves you wrong must be ${sign > 0 ? 'below' : 'above'} today's $${v.price}.`)
    const wrong = given ?? round(v.price * (1 - sign * 0.16))
    const behind = cross ? money : exposure / leverage
    const effective = exposure / behind
    const basis = v.basis === 'down' ? v.down : v.all
    const mid = middle(v.days, v.basis === 'down', v.side)
    const at = (l: number) => rung(l, mid, basis.separate || 1)
    const funding = (notional: number, days = v.days) => (notional * HOURLY * 24 * days * sign) / 100
    const cost = (notional: number, days = v.days) => funding(notional, days) + notional * 2 * FEE
    const need = basis.needs[1]?.leverage ?? 2
    const spare = money - behind
    const more = spare > 0.01 * money ? { extra: spare, effective: exposure / money } : effective > need ? { extra: exposure / need - behind, effective: need } : null
    const now = at(effective)
    const setup: HoldPlan['setup'] = { exposure, leverage, mode: cross ? 'cross' : 'isolated', money, behind, effective, spare: Math.max(spare, 0), now, more: more && { ...more, rung: at(more.effective) } }

    const outcome = (l: number, notional: number, m: number, days: number, stopped = 0): HoldOutcome => {
      const r = rung(l, middle(days, v.basis === 'down', v.side), basis.separate || 1)
      return {
        days, n: basis.n, separate: basis.separate, survivedPct: round(100 - r.liquidatedPct), lowPct: round(100 - r.highPct), highPct: round(100 - r.lowPct), stoppedPct: stopped,
        wonPct: round((100 - r.liquidatedPct) * 0.58), medianUsd: r.liquidatedPct > 50 ? -round(m * 0.41) : round(notional * 0.021), worstUsd: -round(Math.min(m, notional * 0.62)), medianLossUsd: r.liquidatedPct ? -round(m * 0.41) : 0,
      }
    }
    const option = (key: HoldOption['key'], notional: number, m: number, over: Partial<HoldOption> = {}): HoldOption => {
      const l = notional / m
      const liquidation = l > 1 ? round(v.price * (1 - sign * (1 / l - 0.03))) : null
      const hit = (days: number) => (target == null ? null : round((target / v.price - 1) * sign * notional - cost(notional, days)))
      return {
        key, notional: round(notional), money: m, effective: l, leverage: Math.max(Math.ceil(l), 1), liquidation, liquidatedEnd: liquidation && round(liquidation + ((sign * funding(notional)) / notional) * v.price),
        stop: null, stopLossUsd: null, levels: [], costUsd: round(cost(notional)), costPct: round((cost(notional) / m) * 100), atTarget: hit(v.days), twiceAsLong: hit(2 * v.days), atTargetFull: null, twiceAsLongFull: null,
        past: outcome(l, notional, m, v.days), pastTwice: outcome(l, notional, m, 2 * v.days), ...over,
      }
    }
    const lower = money * need
    const levels = Array.from({ length: steps }, (_, i) => ({ price: round(v.price + ((wrong - v.price) * i) / steps), usd: round(lower / steps) }))
    const wide = money / (Math.abs(1 - wrong / v.price) + 0.045)
    const first = option('staged', lower / steps, money)
    const options = [
      option('all_in', money * leverage, money),
      ...(Math.abs(exposure / (money * leverage) - 1) > 0.02 ? [option('yours', exposure, behind)] : []),
      option('lower', lower, money),
      option('staged', lower, money, {
        levels, liquidation: round(v.price * (1 - sign * 0.44)), liquidatedEnd: round(v.price * (1 - sign * 0.43)), atTarget: first.atTarget, twiceAsLong: first.twiceAsLong,
        atTargetFull: target == null ? null : round((target / v.price - 1 + 0.07) * sign * lower), twiceAsLongFull: target == null ? null : round((target / v.price - 1 + 0.06) * sign * lower),
        past: outcome(1.8, lower, money, v.days),
      }),
      option('stop', wide, money, { stop: wrong, stopLossUsd: round(money * 0.86), past: { ...outcome(2, wide, money, v.days, 19.7), worstUsd: -money } }),
      option('one', money, money),
    ]
    const share = (pct: number) => (pct === 0 ? 'none' : `${Math.round(pct)}%`)
    const what = `past ${v.days}-day ${v.side === 'long' ? 'hold' : 'short'}s of ${v.symbol}${v.basis === 'down' ? ` that started ${v.downPct}% or more below its 52-week high` : ''}`
    const usd = (x: number) => `$${Math.ceil(x).toLocaleString('en-US')}`
    return {
      ...v, setup, target, wrong, wrongAssumed: given == null,
      answer: !basis.n
        ? [`${v.symbol} has ${v.history.sessions} days of price history here, too few to look back on a ${v.days}-day hold.`]
        : [
            `${cross ? `In cross margin, ${usd(exposure)} with ${usd(money)} behind it (effective ${round(effective)}×)` : `At ${leverage}× isolated`}, ${share(now.liquidatedPct)} of ${what} were liquidated.`,
            ...(setup.more ? [`With ${usd(setup.more.extra)} more behind it (effective ${Math.round(setup.more.effective * 10) / 10}×): ${share(setup.more.rung.liquidatedPct)}.`] : []),
            ...(now.wonLaterPct ? [`Of the liquidated ones, ${share(now.wonLaterPct)} would have ended in profit had they survived.`] : []),
          ],
      collateral: basis.needs.map((n) => ({ ...n, usd: round((n.collateralPct / 100) * exposure) })),
      cost: {
        now: round(funding(exposure) * 0.7), average: round(funding(exposure)), high: round(funding(exposure) * 1.9), fees: round(exposure * 2 * FEE), breakEvenPct: round((cost(exposure) / exposure) * 100),
        ofMargin: [1, 2, 3, 5, 10, 20].map((l) => ({ leverage: l, nowPct: round((cost(exposure) / exposure) * 70 * l), averagePct: round((cost(exposure) / exposure) * 100 * l), highPct: round((cost(exposure) / exposure) * 185 * l) })),
      },
      options: basis.n ? options : [],
    }
  }

  on('GET', '/api/hold/survival', ({ q }) => survival(q))
  on('GET', '/api/hold/plan', ({ q }) => plan(q))
}
