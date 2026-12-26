import { screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../../lib/api'
import { plan, type PlanToday, type Rule, type RuleKey, type RuleSettings, type SizeAnswer } from '../../lib/plan'
import { renderPage, stubSession } from '../../test/utils'
import { RulesCard } from './RulesCard'
import { saveText } from './RulesForm'
import { RulesPage } from './RulesPage'

const rule = (key: RuleKey, mode: Rule['mode'], value: number, losses = 0): Rule => ({ key, mode, value, unit: 'pct', losses })
const suggested = [rule('dayLoss', 'stop', 3), rule('coolDown', 'remind', 60, 3), rule('stopRequired', 'remind', 0), rule('riskPerTrade', 'remind', 1), rule('earnings', 'remind', 24)]
const settings = (over: Partial<RuleSettings> = {}): RuleSettings => ({ timeZone: 'Asia/Jakarta', nextTimeZone: null, rules: [], pending: [], suggested, ...over })
const period = { endsAt: '2026-12-26T17:00:00Z', pnl: -1200, pnlPct: -1.2, limitUsd: 3000, mode: 'stop' as const, hit: false, reachedAt: null }
const today: PlanToday = {
  timeZone: 'Asia/Jakarta', rules: 1, equity: 98_800, day: period, week: { ...period, limitUsd: null, mode: '' }, openRiskUsd: 2100, openRiskPct: 2.13, unstopped: ['ETH'], leverage: 1.4, positions: 2, losingStreak: 0, coolDownUntil: null,
}

beforeEach(() => {
  stubSession()
  vi.spyOn(plan, 'rules').mockResolvedValue(settings())
  vi.spyOn(plan, 'today').mockResolvedValue(today)
  vi.spyOn(plan, 'real').mockResolvedValue({ timeZone: 'Asia/Jakarta', rules: 0, accounts: [] })
  vi.spyOn(plan, 'overrides').mockResolvedValue({ days: 90, overrides: [], worst: { trades: 0, broke: 0 } })
  vi.spyOn(plan, 'size').mockResolvedValue({ equity: 98_800, entry: 172.4, size: null, range: null, stops: [] })
})
const modeOf = (name: string) => within(screen.getByRole('group', { name }))

describe('/account/rules', () => {
  it('starts with everything off, and saves only what is turned on, with the suggested number', async () => {
    const save = vi.spyOn(plan, 'saveRules').mockImplementation(async (timeZone, rules) => settings({ timeZone, rules }))
    const { user } = renderPage(<RulesPage />)
    await screen.findByRole('heading', { name: 'Daily loss limit' })
    for (const off of screen.getAllByRole('button', { name: 'Off' })) expect(off).toHaveAttribute('aria-pressed', 'true')
    expect(screen.queryByRole('button', { name: 'Save rules' })).toBeNull()

    await user.click(modeOf('Daily loss limit').getByRole('button', { name: 'Stop me' }))
    await user.click(modeOf('Always a stop').getByRole('button', { name: 'Remind me' }))
    const limit = screen.getByLabelText('Daily loss limit, percent')
    expect(limit).toHaveValue(3)
    await user.clear(limit)
    expect(screen.getByText('Enter a number from 0.1 to 100.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save rules' })).toBeDisabled()
    await user.type(limit, '2.5')
    expect(screen.getByText('2 changes count as soon as you save.')).toBeInTheDocument()
    const reads = vi.mocked(plan.today).mock.calls.length
    await user.click(screen.getByRole('button', { name: 'Save rules' }))
    expect(save).toHaveBeenCalledWith('Asia/Jakarta', [rule('dayLoss', 'stop', 2.5), rule('stopRequired', 'remind', 0)])
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Save rules' })).toBeNull())
    await waitFor(() => expect(vi.mocked(plan.today).mock.calls.length).toBeGreaterThan(reads)) // the limit in dollars is the server's
  })

  it('says a looser rule counts from tomorrow, before and after saving', async () => {
    const now = rule('dayLoss', 'stop', 3)
    vi.mocked(plan.rules).mockResolvedValue(settings({ rules: [now] }))
    vi.spyOn(plan, 'saveRules').mockResolvedValue(settings({ rules: [now], pending: [{ key: 'dayLoss', rule: rule('dayLoss', 'stop', 8), at: '2026-12-26T17:00:00Z' }] }))
    const { user } = renderPage(<RulesPage />)
    const limit = await screen.findByLabelText('Daily loss limit, percent')
    await user.clear(limit)
    await user.type(limit, '8')
    expect(screen.getByText('Looser than now, so it counts from tomorrow.')).toBeInTheDocument()
    expect(screen.getByText('1 change counts from tomorrow.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save rules' }))
    expect(await screen.findByText(/^Until .* the old one stands: 3%, stop me\.$/)).toBeInTheDocument()
    expect(limit).toHaveValue(8) // what the user asked for stays in the field
  })

  it('keeps what was typed when saving fails', async () => {
    vi.spyOn(plan, 'saveRules').mockRejectedValue(new ApiError(400, 'bad_request', 'Pick a time zone, such as Asia/Jakarta.'))
    const { user } = renderPage(<RulesPage />)
    await screen.findByRole('heading', { name: 'Risk per trade' })
    await user.click(modeOf('Risk per trade').getByRole('button', { name: 'Remind me' }))
    await user.click(screen.getByRole('button', { name: 'Save rules' }))
    expect(await screen.findByText('Pick a time zone, such as Asia/Jakarta.')).toBeInTheDocument()
    expect(modeOf('Risk per trade').getByRole('button', { name: 'Remind me' })).toHaveAttribute('aria-pressed', 'true')
  })

  it('says how to go on when the rules do not load', async () => {
    vi.mocked(plan.rules).mockRejectedValueOnce(new ApiError(503, 'upstream', 'Try later.'))
    const { user } = renderPage(<RulesPage />)
    expect(await screen.findByText('Your rules didn’t load')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByRole('heading', { name: 'Daily loss limit' })).toBeInTheDocument()
  })

  it('shows how many of the worst trades broke a rule, and each one', async () => {
    vi.mocked(plan.overrides).mockResolvedValue({
      days: 90,
      worst: { trades: 7, broke: 5 },
      overrides: [{ tradeId: 't1', symbol: 'NVDA', side: 'buy', key: 'riskPerTrade', text: 'This position loses $4,000 at its stop, 4% of your equity. Your limit is 1%.', ticked: true, at: '2026-12-20T09:00:00Z', pnl: -3900 }],
    })
    renderPage(<RulesPage />)
    expect(await screen.findByText(/5 of your 7 worst trades/)).toBeInTheDocument()
    expect(screen.getByText(/This position loses \$4,000 at its stop/)).toBeInTheDocument()
  })
})

describe('the rules on real money', () => {
  const account = {
    id: 'a1', name: 'Main', venue: 'popdex' as const, syncedAt: null, unread: '', day: { pnl: -412, estimated: true, note: '' }, week: { pnl: null, estimated: false, note: 'The price of ETH when it began isn’t known here.' },
    findings: [
      { key: 'stopRequired' as const, mode: 'remind' as const, level: 'broken' as const, text: 'No stop on ETH.' },
      { key: 'weekLoss' as const, mode: 'stop' as const, level: 'unknown' as const, text: 'The result this week isn’t known.' },
      { key: 'positions' as const, mode: 'remind' as const, level: 'ok' as const, text: '1 open position, limit 5.' },
    ],
  }
  const real = () => within(screen.getByRole('heading', { name: 'Real money' }).closest('.card') as HTMLElement)

  it('says what is broken, what is not known, and that nothing there is held back', async () => {
    vi.mocked(plan.real).mockResolvedValue({ timeZone: '', rules: 3, accounts: [account, { ...account, id: 'a2', name: 'Old file', venue: 'import', unread: 'This account comes from a file.', findings: [] }] })
    renderPage(<RulesPage />)
    const main = within(await screen.findByRole('region', { name: 'Main' }))
    expect(main.getByText('No stop on ETH.')).toBeVisible()
    expect(main.getByText('Always a stop').nextSibling?.nextSibling).toHaveTextContent('Broken')
    expect(main.getByText('≈ -$412')).toBeVisible()
    expect(main.getByText('Weekly loss limit').nextSibling?.nextSibling).toHaveTextContent('Not known')
    expect(main.getByText('1 rule is kept')).toBeVisible()
    expect(real().getByText(/can’t hold back an order on your exchange/)).toBeVisible()
    expect(within(screen.getByRole('region', { name: 'Old file' })).getByText('Not checked. This account comes from a file.')).toBeVisible()
  })

  it('names the exchange an account is read from', async () => {
    vi.mocked(plan.real).mockResolvedValue({ timeZone: '', rules: 3, accounts: [{ ...account, venue: 'binance' }, { ...account, id: 'a2', name: 'Second', venue: 'bitget' }] })
    renderPage(<RulesPage />)
    expect(await screen.findByRole('region', { name: 'Main' })).toHaveTextContent('Binance')
    expect(screen.getByRole('region', { name: 'Second' })).toHaveTextContent('Bitget')
  })

  it('keeps the last answer when the next read fails, and says so', async () => {
    vi.mocked(plan.real).mockRejectedValueOnce(new ApiError(500, 'internal', 'Something went wrong.'))
    const { user } = renderPage(<RulesPage />)
    expect(await screen.findByText(/Something went wrong\./)).toBeVisible()
    expect(real().queryByText(/kept/)).toBeNull()
    await user.click(real().getByRole('button', { name: 'Try again' }))
    expect(await screen.findByRole('link', { name: 'Open My trades' })).toHaveAttribute('href', '/live')
  })
})

it('a limit reached earlier today stays reached after the money is won back', async () => {
  vi.mocked(plan.today).mockResolvedValue({ ...today, day: { ...period, pnl: 40, hit: true, reachedAt: '2026-12-26T08:30:00Z' } })
  renderPage(<RulesPage />)
  expect(await screen.findByText(/^limit \$3,000 reached at /)).toBeVisible()
  expect(await screen.findByText(/holds until your next day, or the next Monday, even if you win the money back/)).toBeVisible()
})

describe('the sizer', () => {
  const sized: SizeAnswer = {
    equity: 2500, entry: 172.4, range: { usd: 5.2, pct: 3 }, stops: [],
    size: { qty: 2.2, notional: 379.28, riskUsd: 25, costs: 0.5, stopPct: 6, leverage: 20, margin: 18.96, fits: true, liquidated: true, liquidation: 164.9, warning: 'At 20× a 4.4% fall ends this position. Your stop is 6% away, so it would be liquidated first.' },
  }
  it('sizes an account elsewhere from typed numbers, marked as a calculation, with no way to order', async () => {
    const size = vi.mocked(plan.size)
    const { user } = renderPage(<RulesPage />)
    await user.click(await screen.findByRole('button', { name: 'Another account' }))
    expect(screen.getByText('Calculation only')).toBeInTheDocument()
    expect(screen.getByText('Type the account’s equity to size from it.')).toBeInTheDocument()
    size.mockResolvedValue(sized)
    await user.type(screen.getByLabelText('Equity (USD)'), '2500')
    await user.type(screen.getByLabelText('Leverage (×)'), '20')
    await user.type(screen.getByLabelText('Stop loss'), '162')
    await waitFor(() =>
      expect(size).toHaveBeenLastCalledWith({ symbol: 'NVDA', side: 'buy', riskPct: 1, stopLoss: 162, leverage: 20, equity: 2500, feePct: 0.05, margin: 'isolated' }, expect.any(AbortSignal)),
    )
    expect(await screen.findByText(/^At 20× a 4\.4% fall ends this position\./)).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /ticket$/ })).toBeNull()
  })
})

it('the way in from Account names today’s limit, and invites when nothing is set', async () => {
  const { unmount } = renderPage(<RulesCard />)
  expect(await screen.findByText('1 rule on. Today -$1,200, limit $3,000.')).toBeInTheDocument()
  unmount()
  vi.mocked(plan.today).mockResolvedValue({ ...today, rules: 0, day: { ...period, limitUsd: null, mode: '' } })
  renderPage(<RulesCard />)
  expect(await screen.findByRole('link', { name: 'Set my rules' })).toHaveAttribute('href', '/account/rules')
})

it('saveText says what counts when', () => {
  expect([saveText(1, 0, false), saveText(2, 0, false), saveText(0, 1, false), saveText(2, 1, false), saveText(0, 0, true)]).toEqual([
    '1 change counts as soon as you save.', '2 changes count as soon as you save.', '1 change counts from tomorrow.', '2 changes count now, 1 from tomorrow.', 'A new time zone for your day.',
  ])
})
