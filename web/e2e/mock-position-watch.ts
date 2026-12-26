// The mock API's position watch (contract "Position watch"): every open position of the mock's real accounts and paper
// account, with the notes the server would write about its distance to liquidation, its stop and its price.
import type { LiveAccount } from '../src/lib/live'
import type { WatchedPosition, WatchSettings } from '../src/lib/positionWatch'
import type { Portfolio } from '../src/lib/types'

type Ctx = { s: object; body: any; id: string }
type On = (method: string, path: string, handler: (c: Ctx) => unknown, status?: number) => unknown
type Failure = new (status: number, code: string, msg: string) => Error
type Open = Pick<WatchedPosition, 'account' | 'accountId' | 'entryId' | 'symbol' | 'contract' | 'marginMode' | 'side' | 'leverage'> & {
  away: number | null; blind: boolean; liquidation: number | null; stops: string; stop: number | null; beyond: boolean
}

export const WATCH_DEFAULTS: WatchSettings = {
  liquidation: { on: true, steps: [{ pct: 5, days: 3 }, { pct: 3, days: 1.5 }, { pct: 1, days: 0.5 }] },
  noStop: { on: true, minutes: 10 }, stopBeyond: { on: true }, break: { on: true, hours: 12 }, results: { on: true, days: 3 },
  funding: { on: true, marginPct: 10, dayPct: 2 }, blind: { on: true },
}
const NORMAL_DAY = 1.6
const pct = (x: number) => `${Number(x.toFixed(1))}%`
const price = (x: number | null) => `$${(x ?? 0).toFixed(2)}`

export function registerPositionWatch(on: On, Fail: Failure, real: (s: object) => LiveAccount[], paper: (s: object) => Portfolio) {
  const kept = new WeakMap<object, { settings: WatchSettings; quiet: Map<string, string> }>()
  const of = (s: object) => kept.get(s) ?? kept.set(s, { settings: WATCH_DEFAULTS, quiet: new Map() }).get(s)!

  const open = (s: object): Open[] => [
    ...real(s).flatMap((a) =>
      a.positions.map((p) => ({
        account: 'real' as const, accountId: a.id, entryId: p.id, symbol: p.symbol, contract: p.venueSymbol, marginMode: p.marginMode, side: p.side, leverage: p.leverage ?? 0,
        away: p.liquidationMovePct == null ? null : Math.abs(p.liquidationMovePct), blind: p.liquidationMovePct == null, liquidation: p.liquidationPrice, stops: p.stops, stop: p.stop?.price ?? null, beyond: !!p.stop?.pastLiquidation,
      })),
    ),
    ...paper(s).positions.map((p) => {
      const liquidation = p.perp?.liquidationPrice ?? null
      return {
        account: 'paper' as const, accountId: '', entryId: '', symbol: p.symbol, contract: p.symbol, marginMode: '' as const, side: p.qty > 0 ? ('long' as const) : ('short' as const), leverage: p.perp?.leverage ?? 1,
        away: liquidation && Math.abs(liquidation / p.markPrice - 1) * 100, blind: false, liquidation, stops: p.stopLoss == null ? 'none' : 'set', stop: p.stopLoss ?? null, beyond: false,
      }
    }),
  ]
  const see = (s: object, x: Open): WatchedPosition => {
    const { settings, quiet } = of(s)
    const name = `${x.symbol} ${x.side}${x.leverage > 1 ? ` ${x.leverage}×` : ''}`
    const act = x.account === 'real' ? " Do this on the exchange; Foretrade can't." : ''
    const reached = x.away == null || !settings.liquidation.on ? 0 : settings.liquidation.steps.filter((l) => x.away! <= Math.max(l.pct, l.days * NORMAL_DAY)).length
    const notes: WatchedPosition['notes'] = []
    if (x.blind) notes.push({ check: 'blind', text: `The watch can't see ${name}.`, about: 'There is no live price for it. Until it can, no warning about liquidation can reach you. Look at the exchange yourself.' })
    if (reached)
      notes.push({
        check: 'liquidation', text: `A ${pct(x.away!)} ${x.side === 'long' ? 'fall' : 'rise'} liquidates ${name}.`,
        about: `Liquidation at ${price(x.liquidation)}. A normal day moves ${x.symbol} by ${pct(NORMAL_DAY)}, so that is ${(x.away! / NORMAL_DAY).toFixed(1)} normal days away. Making the position smaller moves the liquidation away.${act}`,
      })
    if (x.beyond && settings.stopBeyond.on)
      notes.push({ check: 'stopBeyond', text: `Liquidation comes before the stop on ${name}.`, about: `The stop at ${price(x.stop)} is beyond the liquidation at ${price(x.liquidation)}, so it can't save the position. Move the stop closer than ${price(x.liquidation)}.${act}` })
    if (x.stops === 'none' && x.leverage !== 1 && settings.noStop.on)
      notes.push({ check: 'noStop', text: `${name} has no stop.`, about: `${x.away == null ? 'Nothing closes it before liquidation does.' : `A ${pct(x.away)} ${x.side === 'long' ? 'fall' : 'rise'} liquidates it, and nothing closes it before that.`} Set a stop.${act}` })
    const id = [x.account, x.accountId, x.entryId || x.contract, x.side].join('-')
    return {
      id, account: x.account, accountId: x.accountId, entryId: x.entryId, symbol: x.symbol, contract: x.contract, marginMode: x.marginMode, side: x.side, leverage: x.leverage,
      status: x.blind ? 'unseen' : reached > 1 ? 'danger' : notes.length ? 'careful' : 'watching', awayPct: x.away, normalDayPct: NORMAL_DAY, notes, snoozedUntil: quiet.get(id) ?? null, checkedAt: new Date().toISOString(),
    }
  }

  on('GET', '/api/position-watch', ({ s }) => ({ settings: of(s).settings, defaults: WATCH_DEFAULTS, positions: open(s).map((x) => see(s, x)) }))
  on('PUT', '/api/position-watch/settings', ({ s, body }) => {
    if (body.liquidation?.steps?.length !== 3) throw new Fail(400, 'bad_request', 'Three distances to the liquidation are needed.')
    of(s).settings = body
    return { settings: body }
  })
  on('PUT', '/api/position-watch/positions/:id/snooze', ({ s, id, body }) => {
    const x = open(s).find((o) => see(s, o).id === id)
    if (!x) throw new Fail(404, 'not_found', 'Not found.')
    if (body.hours) of(s).quiet.set(id, new Date(Date.now() + body.hours * 3_600_000).toISOString())
    else of(s).quiet.delete(id)
    return { position: see(s, x) }
  })
}
