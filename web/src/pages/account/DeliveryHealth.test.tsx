import { screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { api } from '../../lib/api'
import type { ChannelHealth, NotificationChannels } from '../../lib/types'
import * as fx from '../../test/fixtures'
import { renderPage, stubSession } from '../../test/utils'
import { NotificationSettings } from './NotificationSettings'

const min = (n: number) => new Date(Date.now() + n * 60_000).toISOString()

function open(over: Partial<NotificationChannels>, at = '/account') {
  stubSession().notificationChannels.mockResolvedValue({ channels: fx.notificationChannels(over) })
  return renderPage(<NotificationSettings />, { route: at })
}
const withEmail = (email: Partial<ChannelHealth>) => {
  const base = fx.notificationChannels()
  return { email: { ...base.email, enabled: true }, health: { ...base.health!, email: fx.channelHealth(email) } }
}
const email = async () => within(await screen.findByRole('region', { name: 'Email notifications' }))

describe('how each channel is doing', () => {
  it('says nothing was sent yet, and nothing at all for a channel that is off', async () => {
    open(withEmail({}))
    expect((await email()).getByText('Nothing sent yet.')).toBeInTheDocument()
    expect(screen.getAllByText('Nothing sent yet.')).toHaveLength(1)
  })

  it('says what is wrong, what waits and what was lost', async () => {
    open(withEmail({ sentAt: min(-180), failedAt: min(-4), error: "The mail service didn't answer.", failing: true, waiting: 2, nextTry: min(9.5), undelivered: 1 }))
    const e = await email()
    expect(e.getByText('Last sent 3h ago.')).toBeInTheDocument()
    expect(e.getByText("Not getting through, last tried 4m ago: The mail service didn't answer.")).toBeInTheDocument()
    expect(e.getByText('2 messages waiting. Next try in 10 min.')).toBeInTheDocument()
    expect(e.getByText('1 message in the last 14 days did not arrive. The bell has them.')).toBeInTheDocument()
  })

  it('keeps an old problem apart from one that is still there', async () => {
    open(withEmail({ sentAt: min(-1), failedAt: min(-120), error: 'Too many messages.' }))
    const e = await email()
    expect(e.getByText('Last problem 2h ago: Too many messages.')).toBeInTheDocument()
    expect(e.queryByText(/Not getting through/)).toBeNull()
  })

  it('reports a test channel by channel', async () => {
    vi.spyOn(api, 'testNotificationChannels').mockResolvedValue({ email: 'sent', lark: 'off', push: 'Sent to 1 of 2 devices. iPhone: No answer.', telegram: 'off' })
    const { user } = open(withEmail({}))
    await user.click(await screen.findByRole('button', { name: 'Send a test' }))
    const result = await screen.findByRole('status', { name: 'Test result' })
    expect(within(result).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['Your devices: Sent to 1 of 2 devices. iPhone: No answer.', 'Email: sent'])
    expect(result).toHaveTextContent('Sent means its service took the message.')
  })

  it('turns the daily message on in the time zone of this browser', async () => {
    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone
    const put = vi.spyOn(api, 'updateNotificationChannels').mockResolvedValue({ channels: fx.notificationChannels({ alive: { enabled: true, at: '08:00', timeZone: 'Asia/Ho_Chi_Minh' } }) })
    const { user } = open({})
    const daily = await screen.findByRole('checkbox', { name: 'Tell me every day that Foretrade is running' })
    expect(daily).not.toBeChecked()
    await user.click(daily)
    expect(put).toHaveBeenCalledWith({ alive: true, quiet: { timeZone: zone } })
    expect(await screen.findByText(/One quiet message at 08:00 \(Asia\/Ho Chi Minh\)/)).toBeInTheDocument()
  })

  it("leaves the user's own quiet hours alone", async () => {
    const put = vi.spyOn(api, 'updateNotificationChannels').mockResolvedValue({ channels: fx.notificationChannels() })
    const { user } = open({ quiet: { enabled: true, from: '23:00', to: '07:30', timeZone: 'Asia/Tokyo', urgentThrough: true } })
    await user.click(await screen.findByRole('checkbox', { name: 'Tell me every day that Foretrade is running' }))
    expect(put).toHaveBeenCalledWith({ alive: true })
  })

  it('works against an API that says nothing of this', async () => {
    open({ email: { enabled: true, address: 'demo@example.com', available: true }, health: undefined, alive: undefined })
    expect(await screen.findByRole('checkbox', { name: 'Email me at demo@example.com' })).toBeChecked()
    expect(screen.queryByText('Nothing sent yet.')).toBeNull()
    expect(screen.queryByRole('checkbox', { name: /every day/ })).toBeNull()
  })

  it('scrolls to itself from a message about a channel', async () => {
    const scroll = vi.fn()
    Element.prototype.scrollIntoView = scroll
    open({}, '/account#notifications')
    await screen.findByRole('button', { name: 'Send a test' })
    expect(scroll.mock.contexts).toEqual([document.querySelector('[data-scroll=notifications]')])
  })
})
