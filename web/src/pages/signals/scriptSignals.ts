// Script alerts: the messages to paste, and how a received signal reads.
import type { ScriptAlertServer, ScriptSignal, Side } from '../../lib/types'

export type Sender = 'openmarket' | 'tradingview'
export const SENDERS: { value: Sender; label: string }[] = [
  { value: 'openmarket', label: 'OpenMarket' },
  { value: 'tradingview', label: 'TradingView' },
]
/** What an alert says. A TradingView strategy fills in buy or sell itself. */
export type AlertAction = 'buy' | 'sell' | 'close' | 'strategy'

export const OPENMARKET_MESSAGE_LIMIT = 200 // characters of a script's alert() message

/** The message to paste into the sender's alert: a JSON object, every value in quotes so an unfilled one is still valid JSON. */
export const template = (sender: Sender, action: AlertAction) =>
  sender === 'openmarket'
    ? `{"symbol":"{{symbol}}","action":"${action === 'strategy' ? 'buy' : action}","price":"{{close}}"}`
    : `{"symbol":"{{ticker}}","exchange":"{{exchange}}","action":"${action === 'strategy' ? '{{strategy.order.action}}' : action}","price":"{{close}}","interval":"{{interval}}","time":"{{time}}"}`

const PUBLIC = 'Give Foretrade a public https:// address, such as a domain name or a tunnel to this computer, and set APP_URL to it.'

/** What to tell the user about this server's address for the sender, or '' when nothing is known to be in the way. */
export function reachProblem(server: ScriptAlertServer, sender: Sender) {
  const blocked = blocker(server, sender)
  if (blocked) return `${blocked} Until then, only "Send a test" works.`
  return server.https ? '' : `${server.origin} isn't https, so your private address could be read on its way here. Put Foretrade behind https if you can.`
}

function blocker({ origin, problem, https }: ScriptAlertServer, sender: Sender) {
  const name = sender === 'openmarket' ? 'OpenMarket' : 'TradingView'
  if (problem === 'unset') return `Foretrade doesn't know its own public address, so ${name} can't reach it. ${PUBLIC}`
  if (problem === 'local') return `${name} can't reach ${origin}: that address works only on the computer Foretrade runs on. ${PUBLIC}`
  if (problem === 'private') return `${name} can't reach ${origin}: that address works only inside your own network. ${PUBLIC}`
  if (sender === 'openmarket')
    return https ? '' : `OpenMarket sends only to https:// addresses, and this one is ${origin}. Put Foretrade behind https and set APP_URL to that address.`
  if (problem === 'ipv6') return `TradingView can't reach ${origin}: it doesn't support IPv6 addresses. ${PUBLIC}`
  if (problem === 'port') return `TradingView can't reach ${origin}: it sends only to ports 80 and 443. Serve Foretrade on one of them and set APP_URL to that address.`
  return ''
}

const VERB = { buy: 'Buy', sell: 'Sell', close: 'Close' } as const

/** "Buy NVDA", "Sell NYSE:GME", "Not understood". */
export const signalTitle = (s: ScriptSignal) => (s.status === 'not_understood' || !s.action ? 'Not understood' : `${VERB[s.action]} ${s.symbol ?? s.ticker}`)

/** "Price 180.5 · interval 60 · sent as NVDAUSDT". The price has no currency: the message doesn't say one. */
export function signalFacts(s: ScriptSignal) {
  const facts = []
  if (s.price != null) facts.push(`Price ${s.price.toLocaleString('en-US', { maximumSignificantDigits: 12 })}`)
  if (s.interval) facts.push(`interval ${s.interval}`)
  if (s.symbol && s.ticker !== s.symbol) facts.push(`sent as ${s.ticker}`)
  return facts.join(' · ')
}

/** The ticket's side: a buy or sell as sent, a close against the position held; null when there is nothing to close. */
export function ticketSide(action: ScriptSignal['action'], heldQty: number): Side | null {
  if (action === 'buy' || action === 'sell') return action
  return action === 'close' && heldQty !== 0 ? (heldQty > 0 ? 'sell' : 'buy') : null
}

/** A received message laid out to read: JSON indented, anything else as it came. */
export function readable(raw: string) {
  try {
    const value: unknown = JSON.parse(raw)
    return value !== null && typeof value === 'object' ? JSON.stringify(value, null, 2) : raw
  } catch {
    return raw
  }
}
