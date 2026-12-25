import type { HoldTicket } from '../../lib/hold'
import { LEVERAGES, blankTicket, type Ticket } from '../trade/OrderTicket'
import { roundPrice } from '../trade/util'

/**
 * A holding plan's order as the paper ticket's fields. Perp rules: `amount` is the position and the leverage is the
 * account's own. Standard rules: `amount` is the margin at one of the ticket's steps, the nearest not above the plan's,
 * so the position is the plan's and never sits nearer to its liquidation.
 */
export function holdTicket(h: HoldTicket, perp: boolean): Ticket {
  const leverage = perp || h.limit != null ? 1 : LEVERAGES.findLast((l) => l <= h.leverage)! // limit orders stay 1×
  const price = (p: number | null) => (p == null ? '' : String(roundPrice(p)))
  return {
    ...blankTicket(h.side),
    amount: String(Math.floor((h.notional / leverage) * 100) / 100),
    stop: price(h.stop),
    take: price(h.take),
    limit: price(h.limit),
    source: 'hold',
    note: 'Holding plan',
    leverage,
    perpLeverage: h.leverage,
  }
}
