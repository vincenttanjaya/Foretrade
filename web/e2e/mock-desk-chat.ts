// The agent's answers about the user's own desk (contract "Agent chat"): one turn per card, on the account as it stands.
// Only the prompts below are taken; every other message gets the turn it had.
import { randomUUID } from 'node:crypto'
import type { DeskCard } from '../src/lib/deskCards'
import type { ChatStreamEvent, Portfolio } from '../src/lib/types'
import { closeCard, exitsCard, holdPlan, noteCard, rule, ruleCard, watchCard } from '../src/test/deskCards'

type Answer = { tool: string; label: string; summary: string; text: string; card?: DeskCard }
const round = (x: number) => Math.round(x)

const TURNS: [RegExp, (p: Portfolio) => Answer][] = [
  [/^can i hold nvda/i, () => ({
    tool: 'check_hold', label: 'Testing the hold: NVDA', summary: '78% of past holds liquidated',
    text: 'Not at 20×. Most past holds that long were liquidated before the end.', card: { type: 'hold_plan', data: holdPlan() } })],
  [/^what needs my attention/i, () => ({
    tool: 'get_my_desk', label: 'Looking at what needs you', summary: '1 thing',
    text: 'One thing: your **paper** ETH long has no stop. Your real positions could not be read just now, so I can’t say they are fine.' })],
  [/^put a stop and a trail on eth/i, (p) => {
    const eth = p.positions.find((x) => x.symbol === 'ETH')!
    const [stop, target] = [round(eth.markPrice * 0.95), round(eth.markPrice * 1.1)]
    const d = exitsCard()
    return {
      tool: 'propose_exits', label: 'Preparing exits: ETH', summary: 'Exits card ready', text: 'Half comes off at the target and the rest trails.',
      card: { type: 'exits', data: {
        ...d, qty: eth.qty, markPrice: eth.markPrice, avgPrice: eth.avgPrice, current: { stopLoss: eth.stopLoss, takeProfit: eth.takeProfit, exits: null },
        after: { stopLoss: stop, takeProfit: null, exits: { ...d.after.exits!, targets: [{ ...d.after.exits!.targets[0], price: target, qty: eth.qty / 2 }], trail: { ...d.after.exits!.trail!, armPrice: eth.avgPrice * 1.06 } } },
        plan: { targets: [{ price: target, sharePct: 50 }], trail: { pct: 5, armPct: 6 } }, set: { stopLoss: stop }, rationale: 'Nothing limits the loss today. This does.',
      } },
    }
  }],
  [/^close half my eth/i, (p) => {
    const eth = p.positions.find((x) => x.symbol === 'ETH')!
    return {
      tool: 'propose_close', label: 'Preparing a close: ETH', summary: 'Close card ready', text: 'Here is the close.',
      card: { type: 'close', data: closeCard({ proposalId: randomUUID(), qty: eth.qty, markPrice: eth.markPrice, value: Math.abs(eth.marketValue) / 2, pnl: eth.unrealizedPnl / 2 }) } }
  }],
  [/^watch nvda/i, () => ({ tool: 'propose_watch', label: 'Preparing a watchlist entry: NVDA', summary: 'Watchlist card ready', text: 'Ready to add.', card: { type: 'watch', data: watchCard() } })],
  [/^limit my risk per trade/i, () => ({ tool: 'propose_rule', label: 'Preparing a rule', summary: 'Rule card ready', text: 'One percent is a common start.', card: { type: 'rule', data: ruleCard() } })],
  [/^let me risk 3%/i, () => ({
    tool: 'propose_rule', label: 'Preparing a rule', summary: 'Rule card ready', text: 'That loosens your limit, so it waits.',
    card: { type: 'rule', data: ruleCard({ current: rule('riskPerTrade', 'stop', 1), proposed: rule('riskPerTrade', 'stop', 3), waitsTo: new Date((Math.floor(Date.now() / 86_400_000) + 1) * 86_400_000).toISOString(), rationale: '' }) } })],
  [/^note on my last trade/i, () => ({
    tool: 'propose_note', label: 'Writing a journal note', summary: 'Note card ready', text: 'Here is the note.',
    card: { type: 'journal_note', data: noteCard({ tradeId: 'p_22222222-0000-4000-8000-000000000001', pnl: null, openedAt: '2026-12-18T09:00:00Z' }) } })],
]

export function deskTurn(chatId: string, title: string, credits: Extract<ChatStreamEvent, { event: 'done' }>['data']['credits'], p: Portfolio, message: string): ChatStreamEvent[] | undefined {
  const a = TURNS.find(([re]) => re.test(message))?.[1](p)
  return a && [
    { event: 'chat', data: { chatId, title } },
    { event: 'tool_call', data: { id: 'desk1', name: a.tool, label: a.label, input: {} } },
    { event: 'tool_result', data: { id: 'desk1', name: a.tool, ok: true, summary: a.summary } },
    { event: 'delta', data: { text: a.text } },
    ...(a.card ? [{ event: 'card' as const, data: a.card }] : []),
    { event: 'done', data: { messageId: randomUUID(), credits } },
  ]
}
