import { describe, expect, it } from 'vitest'
import { secretLike } from '../src/lib/live'
import { followed } from './mock-live'
import { byDanger, danger, exitText, freshness, liquidationText, span, typed, zoneName } from '../src/pages/live/words'

const account = followed('0x1234567890abcdef1234567890abcdef12345678', 'Main')
const of = (symbol: string) => account.positions.find((p) => p.symbol === symbol)!

describe('real positions in words', () => {
  it('says how far the liquidation is and in which direction', () => {
    expect(liquidationText(of('SMSN'))).toBe('4.5% fall to $59.70')
    expect(liquidationText(of('TSLA'))).toBe('13.8% rise to $455.20')
    expect(['SMSN', 'TSLA', 'NVDA', 'NEWCO'].map((s) => danger(of(s)))).toEqual(['close', 'far', 'far', 'unknown'])
    const past = { ...of('NVDA'), liquidationPrice: 185, liquidationMovePct: 2.8, liquidationEstimated: true }
    expect(danger(past)).toBe('past')
    expect(liquidationText(past)).toBe('The price is past the estimated liquidation at $185.00. Check your exchange.')
    expect(danger({ ...of('TSLA'), liquidationMovePct: -1 })).toBe('past')
    expect(liquidationText({ ...of('NVDA'), mark: null, liquidationMovePct: null, liquidationUnknown: 'price' })).toContain('no price for this symbol')
    expect(liquidationText({ ...of('NVDA'), leverage: null, marginMode: '', liquidationMovePct: null, liquidationUnknown: 'leverage' })).toContain('does not tell your leverage')
  })

  it('puts what is past its liquidation before what is close to it, and the unknown last', () => {
    const past = { ...of('NVDA'), symbol: 'PAST', liquidationMovePct: 40 }
    expect(byDanger([{ ...account, positions: [...account.positions, past] }]).map(({ p }) => p.symbol)).toEqual(['PAST', 'SMSN', 'TSLA', 'NVDA', 'NEWCO'])
  })

  it('states a stop with what it costs from here and what it leaves open', () => {
    expect(exitText(of('NVDA'), 'stop')).toBe('$165.00 · 8.3% away · -$825.00 from here')
    expect(exitText({ ...of('NVDA'), stop: { ...of('NVDA').stop!, coversPct: 40, movePct: null, change: null } }, 'stop')).toBe('$165.00 · -$357.50 in all · closes 40% of it')
    expect(exitText(of('SMSN'), 'stop')).toBe('')
  })

  it('says how old the numbers are, and why', () => {
    expect(freshness(account, 40_000)).toEqual({ text: 'Updated 40 s ago', stale: false })
    expect(freshness(account, 600_000)?.stale).toBe(true)
    expect(freshness({ ...account, problem: 'unreachable' }, 300_000)).toEqual({ text: 'PopDEX is not answering. These numbers are 5 min old.', stale: true })
    expect(freshness({ ...account, problem: 'no_account' }, 7_200_000)?.text).toContain('no longer finds this account. These numbers are 2 h old')
    expect(freshness({ ...account, syncedAt: null }, 0)?.text).toBe('Reading the account…')
    expect(freshness({ ...account, venue: 'manual' }, 0)).toBeNull()
    expect([59_000, 60_000, 47 * 3_600_000, 72 * 3_600_000].map(span)).toEqual(['59 s', '1 min', '47 h', '3 days'])
  })

  it('reads typed numbers and refuses the rest', () => {
    expect(['1,234.5', '$20', '.5', '1.', ' 7 ', '1,000,000'].map(typed)).toEqual([1234.5, 20, 0.5, 1, 7, 1_000_000])
    expect(['', 'x', '1,5', '1.2.3', '-3', '1e5', '0x10'].map(typed)).toEqual([null, null, null, null, null, null, null])
    expect([0, 420, -210].map(zoneName)).toEqual(['UTC', 'UTC+7', 'UTC−3:30'])
  })
})

it('knows a secret from an address or a name', () => {
  const phrase = 'test test test test test test test test test test test junk'
  for (const s of ['ab12'.repeat(16), '0x' + 'AB12'.repeat(16), phrase, phrase.replaceAll(' ', ', '), '的 一 是 在 不 了 有 和 人 这 中 大']) expect(secretLike(s)).toBe(true)
  for (const s of ['0x1234567890abcdef1234567890abcdef12345678', 'My PopDEX account for the Asian stocks', '币安 主账户', '']) expect(secretLike(s)).toBe(false)
})
