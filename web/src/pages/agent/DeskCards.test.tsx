import { screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../../lib/api'
import type { DeskCard } from '../../lib/deskCards'
import { exitsApi } from '../../lib/exits'
import { journal } from '../../lib/journal'
import { plan, type RuleSettings } from '../../lib/plan'
import { usePortfolio } from '../../lib/portfolio'
import { watch } from '../../lib/watch'
import { closeCard, exitsCard, holdPlan, noteCard, rule, ruleCard, watchCard } from '../../test/deskCards'
import * as fx from '../../test/fixtures'
import { journalTrade, note } from '../../test/journal'
import { renderPage, stubSession } from '../../test/utils'
import { AgentCard } from './cards'
import { isCard } from './turns'

/** The position as the provider has it, so a test can wait for it and see a confirm's portfolio land. */
function Held() {
  const eth = usePortfolio().portfolio?.positions.find((p) => p.symbol === 'ETH')
  return <output aria-label="ETH held">{eth ? `${eth.qty} stop ${eth.stopLoss}` : 'none'}</output>
}
const show = async (card: DeskCard) => {
  const page = renderPage(<><AgentCard card={card} /><Held /></>)
  await waitFor(() => expect(screen.getByLabelText('ETH held')).not.toHaveTextContent('none'))
  return page
}
const button = (name: string) => screen.getByRole('button', { name })
const settings = (over: Partial<RuleSettings> = {}): RuleSettings => ({ timeZone: 'Asia/Jakarta', nextTimeZone: null, rules: [], pending: [], suggested: [], ...over })
const detail = (n: ReturnType<typeof note> | null) => ({ trade: journalTrade({ note: n }), fills: [], levels: [], setups: [] })

const sends = () => ({
  exits: vi.spyOn(exitsApi, 'set').mockResolvedValue({ portfolio: { ...fx.portfolio, revision: 9, positions: [{ ...fx.position, stopLoss: 2850 }] } }),
  close: vi.spyOn(exitsApi, 'closePart').mockResolvedValue({ trade: fx.trade({ symbol: 'ETH', side: 'sell', qty: 1, price: 3000, realizedPnl: 97 }), portfolio: { ...fx.portfolio, revision: 9, positions: [{ ...fx.position, qty: 1 }] } }),
  watch: vi.spyOn(watch, 'put').mockResolvedValue({ id: 'w1', name: 'Watchlist', items: [] }),
  rules: vi.spyOn(plan, 'rules').mockResolvedValue(settings()),
  save: vi.spyOn(plan, 'saveRules').mockResolvedValue(settings({ rules: [rule('riskPerTrade', 'stop', 1)] })),
  trade: vi.spyOn(journal, 'trade').mockResolvedValue(detail(null)),
  note: vi.spyOn(journal, 'note').mockResolvedValue({ trade: journalTrade() }),
})
let sent: ReturnType<typeof sends>
beforeEach(() => {
  stubSession()
  sent = sends()
})

describe('desk cards', () => {
  it.each<DeskCard>([
    { type: 'hold_plan', data: holdPlan() }, { type: 'exits', data: exitsCard() }, { type: 'close', data: closeCard() },
    { type: 'watch', data: watchCard() }, { type: 'rule', data: ruleCard() }, { type: 'journal_note', data: noteCard() },
  ])('$type sends nothing until its button is pressed', async (card) => {
    expect(isCard(card)).toBe(true) // the conversation drops what it doesn't know
    await show(card)
    for (const spy of Object.values(sent)) expect(spy).not.toHaveBeenCalled()
  })

  it('exits: shows what the position will carry and sends it for the size shown', async () => {
    const { user } = await show({ type: 'exits', data: exitsCard() })
    const rows = screen.getAllByRole('term').map((dt) => dt.parentElement!.textContent)
    expect(rows[0]).toContain('Stop$2,850.00 (-5.0% from mark)')
    expect(rows[1]).toContain('Target 1$3,300.00 (+10.0% from mark)')
    expect(rows[2]).toBe('BeforeStop $2,700.00')
    await user.click(button('Set exits'))
    expect(sent.exits).toHaveBeenCalledWith('ETH', { targets: [{ price: 3300, sharePct: 50 }], trail: { pct: 5, armPct: 6 }, stopLoss: 2850, expectQty: 2, expect: { stopLoss: 2700, takeProfit: null, exits: null } })
    expect(await screen.findByText('Exits set')).toBeInTheDocument()
    expect(screen.getByLabelText('ETH held')).toHaveTextContent('stop 2850')
  })

  it('exits: says so when nothing would limit the loss, and shows a refusal that can be tried again', async () => {
    sent.exits.mockRejectedValueOnce(new ApiError(409, 'conflict', 'The position changed in the meantime. Look at it again, then set its exits.'))
    const { user } = await show({ type: 'exits', data: exitsCard({ after: { stopLoss: null, takeProfit: 3300, exits: null }, plan: {}, set: { stopLoss: null, takeProfit: 3300 } }) })
    expect(screen.getByText('None: nothing limits the loss')).toBeInTheDocument()
    await user.click(button('Set exits'))
    expect(await screen.findByRole('alert')).toHaveTextContent('The position changed in the meantime')
    expect(button('Set exits')).toBeEnabled()
  })

  it('close: closes the part once, and not a position that changed since', async () => {
    const { user } = await show({ type: 'close', data: closeCard() })
    await user.click(button('Close 50%'))
    expect(sent.close).toHaveBeenCalledWith({ symbol: 'ETH', pct: 50, proposalId: closeCard().proposalId, expectQty: 2 })
    expect(await screen.findByText('Closed 1 ETH at $3,000.00, +$97.00')).toBeInTheDocument()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('close: refuses when the position is another size now', async () => {
    const { user } = await show({ type: 'close', data: closeCard({ qty: 5 }) })
    await user.click(button('Close 50%'))
    expect(await screen.findByRole('alert')).toHaveTextContent('This position changed after the card was made')
    expect(sent.close).not.toHaveBeenCalled()
  })

  it('watch: sends only what the card changes', async () => {
    const { user } = await show({ type: 'watch', data: watchCard({ note: null }) })
    await user.click(button('Add to list'))
    expect(sent.watch).toHaveBeenCalledWith('default', 'NVDA', { target: 160, expect: { listed: false, note: '', target: null } })
    expect(await screen.findByText('NVDA is on Watchlist')).toBeInTheDocument()
  })

  it('watch: an old card never goes over a newer note, and one that cannot be checked is refused', async () => {
    sent.watch.mockRejectedValueOnce(new ApiError(409, 'conflict', 'This entry on your list changed after the card was made. Ask again for a fresh one.'))
    const was = { listed: true, note: 'Mine', target: 150 }
    const { user, unmount } = await show({ type: 'watch', data: watchCard({ listed: true, was }) })
    await user.click(button('Save change'))
    expect(sent.watch).toHaveBeenCalledWith('default', 'NVDA', { note: 'Wait for a pullback', target: 160, expect: was })
    expect(await screen.findByRole('alert')).toHaveTextContent('changed after the card was made')
    unmount()
    sent.watch.mockClear()
    const { user: again } = await show({ type: 'watch', data: watchCard({ listed: true, was: undefined }) })
    await again.click(button('Save change'))
    expect(await screen.findByRole('alert')).toHaveTextContent('too old to check')
    expect(sent.watch).not.toHaveBeenCalled()
  })

  it('rule: saves it beside the others, and says when a looser one starts', async () => {
    const [now, next] = [rule('riskPerTrade', 'stop', 1), rule('riskPerTrade', 'stop', 3)]
    const day = rule('dayLoss', 'stop', 3)
    sent.rules.mockResolvedValue(settings({ rules: [day, now] }))
    sent.save.mockResolvedValue(settings({ rules: [day, now], pending: [{ key: 'riskPerTrade', rule: next, at: '2026-12-27T17:00:00Z' }] }))
    const { user } = await show({ type: 'rule', data: ruleCard({ current: now, proposed: next, waitsTo: '2026-12-27T17:00:00Z' }) })
    expect(screen.getByText(/it waits until tomorrow/)).toBeInTheDocument()
    await user.click(button('Save rule'))
    expect(sent.save).toHaveBeenCalledWith('Asia/Jakarta', [day, next])
    expect(await screen.findByText(/^Saved\. Counts from/)).toBeInTheDocument()
  })

  it('rule: does not overwrite one changed since the card', async () => {
    sent.rules.mockResolvedValue(settings({ rules: [rule('riskPerTrade', 'stop', 0.5)] }))
    const { user } = await show({ type: 'rule', data: ruleCard() })
    await user.click(button('Save rule'))
    expect(await screen.findByRole('alert')).toHaveTextContent('This rule changed after the card was made')
    expect(sent.save).not.toHaveBeenCalled()
  })

  it.each([['a card', null], ['a card stored before it knew', undefined]])('rule: %s does not undo a change that waits for tomorrow', async (_, asked) => {
    sent.rules.mockResolvedValue(settings({ pending: [{ key: 'riskPerTrade', rule: rule('riskPerTrade', 'stop', 4), at: '2026-12-27T17:00:00Z' }] }))
    const { user } = await show({ type: 'rule', data: ruleCard({ asked }) })
    await user.click(button('Save rule'))
    expect(await screen.findByRole('alert')).toHaveTextContent('This rule changed after the card was made')
    expect(sent.save).not.toHaveBeenCalled()
  })

  it('note: writes to the trade it names, labelled paper or real, and never over a newer note', async () => {
    const { user } = await show({ type: 'journal_note', data: noteCard({ account: 'real' }) })
    expect(screen.getByText('Journal note · real trade')).toBeInTheDocument()
    expect(screen.getByText('Mistakes').parentElement).toHaveTextContent('None → Chased the price')
    sent.trade.mockResolvedValueOnce(detail(note({ text: 'Typed on the phone.' })))
    await user.click(button('Save note'))
    expect(await screen.findByRole('alert')).toHaveTextContent('This note changed after the card was made')
    expect(sent.note).not.toHaveBeenCalled()
    await user.click(button('Save note'))
    expect(sent.note).toHaveBeenCalledWith(noteCard().tradeId, noteCard().patch)
    expect(await screen.findByText('Note saved')).toBeInTheDocument()
  })

  it('hold: links to the plan and the ticket, and shows no share when there is too little history', async () => {
    const { unmount } = await show({ type: 'hold_plan', data: holdPlan() })
    expect(screen.getByRole('link', { name: 'Open the full plan' }).getAttribute('href')).toMatch(/^\/hold\?.*NVDA/)
    expect(screen.getByRole('link', { name: 'Fill in the safer paper ticket' })).toHaveAttribute('href', '/trade/NVDA?side=buy&from=hold&size=2600&lev=3&stop=118')
    unmount()
    await show({ type: 'hold_plan', data: holdPlan({ known: false, ticket: null, answer: 'Too little history to say.' }) })
    expect(screen.queryByText(/of past holds/)).toBeNull()
    expect(screen.queryByRole('link', { name: 'Fill in the safer paper ticket' })).toBeNull()
  })
})
