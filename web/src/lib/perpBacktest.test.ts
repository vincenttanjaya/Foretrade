import { describe, expect, it } from 'vitest'
import { BLANK_FORM, readForm } from './perpBacktest'

describe('readForm', () => {
  it('leaves what is empty to its default', () => {
    expect(readForm(10, BLANK_FORM)).toEqual({ options: { leverage: 10, mode: 'isolated' }, errors: {} })
  })

  it('reads what was typed, zero included', () => {
    const form = { margin: '25 %', mode: 'cross' as const, fee: '0', slippage: '5', funding: '-0.01', account: '$2,500' }
    expect(readForm(20, form).options).toEqual({ leverage: 20, mode: 'cross', marginPct: 25, feePct: 0, slippageBps: 5, fundingPct: -0.01, accountUsd: 2500 })
  })

  it('names every field that is out of range or no number, and asks for nothing then', () => {
    const { options, errors } = readForm(5, { ...BLANK_FORM, margin: '0', fee: 'x', slippage: '201', funding: '3', account: '99' })
    expect(options).toBeNull()
    expect(errors).toEqual({ margin: 'Enter 1 to 100.', fee: 'Enter 0 to 1.', slippage: 'Enter 0 to 200.', funding: 'Enter -2 to 2.', account: 'Enter 100 to 10,000,000.' })
  })
})
