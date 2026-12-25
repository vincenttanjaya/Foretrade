import { describe, expect, it } from 'vitest'
import { RULE_KEYS, ruleError, ruleValue, sameRule, waits, wished, type Rule, type RuleKey, type RuleSettings } from './plan'

const rule = (key: RuleKey, value: number, over: Partial<Rule> = {}): Rule => ({ key, mode: 'stop', value, unit: 'pct', losses: key === 'coolDown' ? 3 : 0, ...over })

describe('waits: a commitment is loosened only from tomorrow', () => {
  it.each<[string, Rule | undefined, Rule | undefined, boolean]>([
    ['turning a new rule on', undefined, rule('dayLoss', 3), false],
    ['tightening a loss limit', rule('dayLoss', 3), rule('dayLoss', 2), false],
    ['raising a loss limit', rule('dayLoss', 3), rule('dayLoss', 5), true],
    ['raising a loss limit that only reminds', rule('dayLoss', 3, { mode: 'remind' }), rule('dayLoss', 5, { mode: 'remind' }), true],
    ['turning a loss limit off', rule('weekLoss', 6), undefined, true],
    ['a loss limit from % to $', rule('dayLoss', 3), rule('dayLoss', 300, { unit: 'usd' }), true],
    ['stop me to remind me', rule('riskPerTrade', 1), rule('riskPerTrade', 1, { mode: 'remind' }), true],
    ['remind me to stop me', rule('riskPerTrade', 1, { mode: 'remind' }), rule('riskPerTrade', 1), false],
    ['raising a reminder', rule('riskPerTrade', 1, { mode: 'remind' }), rule('riskPerTrade', 9, { mode: 'remind' }), false],
    ['more leverage', rule('totalLeverage', 5), rule('totalLeverage', 20), true],
    ['a shorter earnings window', rule('earnings', 24), rule('earnings', 2), true],
    ['a longer earnings window', rule('earnings', 24), rule('earnings', 48), false],
    ['a lower reward to risk', rule('rewardRisk', 2), rule('rewardRisk', 1), true],
    ['a shorter cool-down', rule('coolDown', 60), rule('coolDown', 30), true],
    ['a cool-down after more losses', rule('coolDown', 60), rule('coolDown', 60, { losses: 5 }), true],
    ['a cool-down after fewer losses', rule('coolDown', 60), rule('coolDown', 60, { losses: 2 }), false],
  ])('%s', (_, now, next, want) => expect(waits(now, next)).toBe(want))
})

it('shows what the user last asked for, a waiting change included', () => {
  const s: RuleSettings = {
    timeZone: 'Asia/Jakarta', nextTimeZone: null, suggested: [],
    rules: [rule('dayLoss', 3), rule('positions', 5), rule('openRisk', 5)],
    pending: [{ key: 'dayLoss', rule: rule('dayLoss', 5), at: '2026-12-26T17:00:00Z' }, { key: 'positions', rule: null, at: '2026-12-26T17:00:00Z' }],
  }
  expect(wished(s, 'dayLoss')?.value).toBe(5)
  expect(wished(s, 'positions')).toBeUndefined()
  expect(wished(s, 'openRisk')?.value).toBe(5)
  expect(wished(s, 'earnings')).toBeUndefined()
  expect(sameRule(undefined, undefined)).toBe(true)
  expect(sameRule(rule('dayLoss', 3), undefined)).toBe(false)
})

it('reads a rule back in words', () => {
  expect(RULE_KEYS).toHaveLength(12)
  expect([
    rule('dayLoss', 3), rule('dayLoss', 1500, { unit: 'usd' }), rule('coolDown', 60), rule('coolDown', 60, { losses: 1 }), rule('stopRequired', 0),
    rule('totalLeverage', 5), rule('positions', 4), rule('earnings', 24), rule('rewardRisk', 1.5),
  ].map(ruleValue)).toEqual(['3%', '$1,500', '60 minutes after 3 losses', '60 minutes after 1 loss', 'on', '5×', '4', '24 hours', '1.5 to 1'])
})

it('says what is wrong with a number before it is sent', () => {
  expect(ruleError(rule('dayLoss', 3))).toBe('')
  expect(ruleError(rule('stopRequired', 0))).toBe('')
  expect(ruleError(rule('dayLoss', NaN))).toBe('Enter a number from 0.1 to 100.')
  expect(ruleError(rule('dayLoss', 101))).toBe('Enter a number from 0.1 to 100.')
  expect(ruleError(rule('dayLoss', 5000, { unit: 'usd' }))).toBe('')
  expect(ruleError(rule('positions', 2.5))).toBe('Enter a whole number from 1 to 100.')
  expect(ruleError(rule('coolDown', 60, { losses: 0 }))).toBe('Start it after 1 to 20 losses in a row.')
  expect(ruleError(rule('coolDown', 60, { losses: NaN }))).toBe('Start it after 1 to 20 losses in a row.')
})
