// The mock API's accounts read with a key (contract "My trades", exchange keys). What the exchange says of a key
// is told by its end: …TRADE can trade, …DOWN can't be checked now, …BLIND shows no futures, …OPEN works from any address.
import type { KeyVenue, LiveAccount } from '../src/lib/live' // a type only: that file needs a browser

export const EXCHANGES = { popdex: 'PopDEX', binance: 'Binance', bitget: 'Bitget' }
export const needsKey = (venue: string): venue is KeyVenue => venue === 'binance' || venue === 'bitget'

type Failure = new (status: number, code: string, msg: string) => Error

const REFUSED = ' Foretrade did not keep the key.'
const TOO_MUCH: Record<KeyVenue, string> = {
  binance:
    'This key can do more than read. At Binance, open API Management, choose this key, then Edit restrictions, and untick: Enable Futures, Enable Withdrawals. Leave only Enable Reading ticked.' + REFUSED,
  bitget: 'This key can do more than read. At Bitget, open API management, edit this key, choose Read-only, and untick: futures orders, withdrawals.' + REFUSED,
}

/** What the server stores and tells of a key it accepts. */
export function checkKey(Fail: Failure, venue: KeyVenue, body: { key?: string; secret?: string; passphrase?: string }): NonNullable<LiveAccount['key']> {
  const name = EXCHANGES[venue]
  const bad = (msg: string) => new Fail(400, 'bad_request', msg)
  const key = body.key ?? ''
  if (!key || !body.secret) throw bad(`Enter both the API key and the secret key ${name} showed you.`)
  if (venue === 'bitget' && !body.passphrase) throw bad('Enter the passphrase you chose when you made the key at Bitget.')
  if (key.endsWith('TRADE')) throw bad(TOO_MUCH[venue])
  if (key.endsWith('DOWN')) throw new Fail(409, 'conflict', `${name} is not answering right now, so the key could not be checked and was not kept. Try again in a minute.`)
  if (key.endsWith('BLIND'))
    throw bad(
      'The key can only read, which is right, but Binance does not show it your futures account. If the key is older than your futures account, delete it and make a new one. ' +
        'Do not tick Enable Futures: that also lets a key trade. If a new key fails too, import a file of your trades instead.' + REFUSED,
    )
  return { hint: key.slice(-4), ipBound: !key.endsWith('OPEN'), checkedAt: new Date(Date.now() - 4 * 60_000).toISOString() }
}
