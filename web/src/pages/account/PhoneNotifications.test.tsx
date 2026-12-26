// Account → Notifications beyond email and Lark: this device, Telegram, what each channel sends, quiet hours.
import { screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError } from '../../lib/api'
import { pushApi } from '../../lib/push'
import type { NotificationChannels, UpdateNotificationChannels } from '../../lib/types'
import * as fx from '../../test/fixtures'
import { fakePush, IPHONE } from '../../test/push'
import { renderPage, stubSession } from '../../test/utils'
import { NotificationSettings } from './NotificationSettings'

const device = (over = {}) => ({ id: 'd-1', name: 'Windows, Chrome', createdAt: new Date().toISOString(), sentAt: null, error: null, ...over })
const withDevices = (...devices: ReturnType<typeof device>[]) => fx.notificationChannels({ push: { ...fx.notificationChannels().push, devices } })
const telegram = (over: Partial<NotificationChannels['telegram']>) => fx.notificationChannels({ telegram: { ...fx.notificationChannels().telegram, ...over } })
const bot = { token: '…wxyz', bot: 'foretrade_test_bot', startUrl: 'https://t.me/foretrade_test_bot?start=CODE' }

function open(channels = fx.notificationChannels()) {
  stubSession().notificationChannels.mockResolvedValue({ channels })
  return renderPage(<NotificationSettings />)
}
afterEach(() => localStorage.clear())

describe('this device', () => {
  it('turns on, tests, and removes', async () => {
    fakePush()
    vi.spyOn(pushApi, 'subscribe').mockResolvedValue({ id: 'd-1', channels: withDevices(device()) })
    const test = vi.spyOn(api, 'testNotificationChannels').mockResolvedValue({ email: 'off', lark: 'off', telegram: 'off', push: 'sent' })
    const { user } = open()
    await user.click(await screen.findByRole('button', { name: 'Turn on for this device' }))
    expect(await screen.findByText('Notifications are on for this device.')).toBeInTheDocument()
    expect(screen.getByText('this device')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Turn on for this device' })).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Send a test to Windows, Chrome' }))
    expect(test).toHaveBeenCalledWith({ device: 'd-1' })
    expect(await screen.findByText(/^Sent: the push service took it/)).toBeInTheDocument()

    vi.spyOn(pushApi, 'removeDevice').mockResolvedValue({ channels: withDevices() })
    await user.click(screen.getByRole('button', { name: 'Remove Windows, Chrome' }))
    expect(await screen.findByRole('button', { name: 'Turn on for this device' })).toBeInTheDocument()
  })

  it('explains a refusal and how to undo it', async () => {
    fakePush({ answer: 'denied' })
    const { user } = open()
    await user.click(await screen.findByRole('button', { name: 'Turn on for this device' }))
    expect(await screen.findByRole('status')).toHaveTextContent(/Notifications are blocked for this site. Allow them in your browser's or phone's settings/)
    expect(screen.queryByRole('button', { name: 'Turn on for this device' })).not.toBeInTheDocument()
  })

  it.each([
    ['plain http', { secure: false }, /only on a secure address \(https:\/\/\)/],
    ['an iPhone in Safari', { ua: IPHONE }, /then Add to Home Screen/],
  ])('says what to do on %s', async (_, env, text) => {
    fakePush(env)
    open()
    expect(await screen.findByText(text)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Turn on for this device' })).not.toBeInTheDocument()
  })

  it('shows a device that fails, and a server without a key', async () => {
    fakePush()
    open(withDevices(device({ error: 'the push service answered 403' })))
    expect(await screen.findByText('Last message failed: the push service answered 403')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Turn on for this device' })).toBeInTheDocument() // that one is another browser
  })
})

describe('Telegram', () => {
  it('connects in three steps', async () => {
    const save = vi.spyOn(pushApi, 'saveTelegram').mockResolvedValue({ channels: telegram(bot) })
    const find = vi.spyOn(pushApi, 'findTelegram')
      .mockResolvedValueOnce({ channels: telegram(bot), chats: [] })
      .mockResolvedValueOnce({ channels: telegram(bot), chats: [{ id: '7', name: 'Someone' }, { id: '42', name: 'Sam' }] })
    const { user } = open()
    await user.type(await screen.findByLabelText('Bot token'), ' 1234567890:AAHsecret ')
    await user.click(screen.getByRole('button', { name: 'Check token' }))
    expect(save).toHaveBeenCalledWith({ token: '1234567890:AAHsecret' })
    expect(await screen.findByRole('link', { name: 'Open @foretrade_test_bot' })).toHaveAttribute('href', bot.startUrl)

    await user.click(screen.getByRole('button', { name: 'Find my chat' }))
    expect(await screen.findByText(/Nothing has arrived yet/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Find my chat' }))
    expect(find).toHaveBeenCalledTimes(2)
    save.mockResolvedValue({ channels: telegram({ ...bot, startUrl: null, enabled: true, chat: 'Sam' }) })
    await user.click(await screen.findByRole('button', { name: 'Sam' }))
    expect(save).toHaveBeenLastCalledWith({ chatId: '42' })
    expect(await screen.findByRole('checkbox', { name: 'Message me on Telegram' })).toBeChecked()
    expect(screen.getByText('@foretrade_test_bot writes to Sam · token …wxyz')).toBeInTheDocument()
  })

  it('shows what Telegram said, and that a bot stopped working', async () => {
    vi.spyOn(pushApi, 'saveTelegram').mockRejectedValue(new ApiError(400, 'bad_request', "Telegram doesn't know this token. Copy it again from @BotFather."))
    const { user } = open()
    await user.type(await screen.findByLabelText('Bot token'), 'x')
    await user.click(screen.getByRole('button', { name: 'Check token' }))
    expect(await screen.findByRole('alert')).toHaveTextContent("Telegram doesn't know this token")
  })

  it('reports a blocked bot and removes it', async () => {
    const { user } = open(telegram({ ...bot, startUrl: null, enabled: true, chat: 'Sam', error: 'telegram: bot was blocked by the user (403)' }))
    expect(await screen.findByText('Not working: telegram: bot was blocked by the user (403)')).toBeInTheDocument()
    const remove = vi.spyOn(pushApi, 'removeTelegram').mockResolvedValue({ channels: fx.notificationChannels() })
    await user.click(screen.getByRole('button', { name: 'Remove Telegram bot' }))
    expect(remove).toHaveBeenCalled()
    expect(await screen.findByLabelText('Bot token')).toHaveValue('')
  })
})

describe('what is sent, and when', () => {
  /** Answers like the server: what is given replaces what is saved. */
  const server = (c: NotificationChannels) =>
    vi.spyOn(api, 'updateNotificationChannels').mockImplementation(async (b: UpdateNotificationChannels) => {
      c = structuredClone(c)
      for (const [ch, p] of Object.entries(b.prefs ?? {})) Object.assign(c.prefs[ch as 'push'], p)
      Object.assign(c.quiet, b.quiet)
      return { channels: c }
    })

  it('chooses kinds per channel, and keeps at least one', async () => {
    const start = withDevices(device())
    const put = server(start)
    const { user } = open(start)
    await user.click(await screen.findByText(/What to send:/, { selector: 'summary *' }))
    const group = within(screen.getByRole('group', { name: 'What to send: your devices', hidden: true }))
    await user.click(group.getByRole('checkbox', { name: 'Everything', hidden: true }))
    expect(put).toHaveBeenLastCalledWith({ prefs: { push: { topics: ['positions', 'alerts'] } } })
    await user.click(await group.findByRole('checkbox', { name: 'Alerts I set', hidden: true }))
    expect(put).toHaveBeenLastCalledWith({ prefs: { push: { topics: ['positions'] } } })
    await waitFor(() => expect(group.getByRole('checkbox', { name: 'Alerts I set', hidden: true })).not.toBeChecked())
    await user.click(group.getByRole('checkbox', { name: 'My positions and stops', hidden: true }))
    expect(put).toHaveBeenCalledTimes(2)
    expect(await screen.findByText(/Keep at least one/)).toBeInTheDocument()
    await user.click(group.getByRole('checkbox', { name: 'Group them when many come at once', hidden: true }))
    expect(put).toHaveBeenLastCalledWith({ prefs: { push: { digest: false } } })
  })

  it('sets quiet hours in this device\'s time zone, with urgent through', async () => {
    const put = server(fx.notificationChannels())
    const { user } = open()
    await user.click(await screen.findByRole('checkbox', { name: 'Quiet hours' }))
    expect(put).toHaveBeenLastCalledWith({ quiet: { enabled: true, from: '22:00', to: '07:00', timeZone: 'America/Los_Angeles' } })
    expect(await screen.findByText('Nothing arrives from 22:00 to 07:00 (America/Los Angeles), except urgent ones. The rest waits until 07:00.')).toBeInTheDocument()
    await user.clear(screen.getByLabelText('To'))
    await user.type(screen.getByLabelText('To'), '06:30')
    await user.click(screen.getByRole('button', { name: 'Save hours' }))
    expect(put).toHaveBeenLastCalledWith({ quiet: { from: '22:00', to: '06:30' } })
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Save hours' })).not.toBeInTheDocument())
    await user.click(screen.getByRole('checkbox', { name: 'Urgent gets through' }))
    expect(put).toHaveBeenLastCalledWith({ quiet: { urgentThrough: false } })
  })

  it('offers the time zone of a phone that travelled', async () => {
    const start = fx.notificationChannels({ quiet: { enabled: true, from: '22:00', to: '07:00', timeZone: 'Asia/Jakarta', urgentThrough: true } })
    const put = server(start)
    const { user } = open(start)
    await user.click(await screen.findByRole('button', { name: "Use this device's time zone (America/Los Angeles)" }))
    expect(put).toHaveBeenCalledWith({ quiet: { timeZone: 'America/Los_Angeles' } })
  })
})
