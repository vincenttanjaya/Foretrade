import { useId, useState } from 'react'
import { Button, buttonClass } from '../../components/ui/Button'
import { Input, Label } from '../../components/ui/Input'
import { errorMessage } from '../../lib/errors'
import { pushApi, type TelegramChat } from '../../lib/push'
import type { NotificationChannels, UpdateNotificationChannels } from '../../lib/types'

type Props = {
  channels: NotificationChannels
  onChange: (c: NotificationChannels, done?: string) => void
  update: (body: UpdateNotificationChannels, what: string, done: string) => void
  disabled: boolean
}

/** The user's own Telegram bot in three steps: make it, say hello to it, connect. */
export function TelegramSettings({ channels, onChange, update, disabled }: Props) {
  const id = useId()
  const t = channels.telegram
  const [token, setToken] = useState('')
  const [chatId, setChatId] = useState('')
  const [chats, setChats] = useState<TelegramChat[] | null>(null) // who wrote, when none sent the code
  const [busy, setBusy] = useState<string | null>(null)
  const [error, setError] = useState('')
  const off = busy != null || disabled

  async function run(what: string, work: () => Promise<void>, failed: string) {
    if (busy) return
    setBusy(what)
    setError('')
    try {
      await work()
    } catch (err) {
      setError(errorMessage(err, failed))
    } finally {
      setBusy(null)
    }
  }
  const connected = (c: NotificationChannels) => {
    setChats(null)
    setChatId('')
    onChange(c, `Telegram is connected${c.telegram.chat ? ` to ${c.telegram.chat}` : ''}. A first message is in the chat.`)
  }
  const saveToken = () =>
    run('token', async () => {
      const { channels } = await pushApi.saveTelegram({ token: token.trim() })
      setToken('')
      setChats(null)
      onChange(channels)
    }, 'Could not check this token.')
  const find = () =>
    run('find', async () => {
      const res = await pushApi.findTelegram()
      if (res.channels.telegram.chat) connected(res.channels)
      else setChats(res.chats)
    }, 'Could not look for your message.')
  const choose = (chat: string) => run(`chat ${chat}`, async () => connected((await pushApi.saveTelegram({ chatId: chat })).channels), 'Could not connect this chat.')
  const remove = () =>
    run('remove', async () => {
      const { channels } = await pushApi.removeTelegram()
      setChats(null)
      onChange(channels, 'Telegram bot removed.')
    }, 'Could not remove the bot.')

  return (
    <section aria-label="Telegram notifications" className="space-y-3 border-t border-border pt-5">
      <h3 className="text-sm font-semibold">Telegram</h3>
      {!t.available && !t.token ? (
        <p className="text-[13px] leading-relaxed text-muted">
          Not set up on this server yet: whoever runs it needs to set <span className="font-mono">SECRET_KEY</span>.
        </p>
      ) : t.chat ? (
        <>
          <label className="flex min-h-11 items-center gap-3 text-sm font-medium">
            <input
              type="checkbox"
              className="size-4 accent-accent"
              checked={t.enabled}
              disabled={off}
              onChange={(e) => update({ telegram: e.target.checked }, 'telegram', e.target.checked ? 'Telegram notifications are on.' : 'Telegram notifications are off.')}
            />
            Message me on Telegram
          </label>
          <p className="text-[13px] text-muted [overflow-wrap:anywhere]">
            @{t.bot} writes to {t.chat} · token {t.token}
          </p>
        </>
      ) : (
        <ol className="space-y-4">
          <Step n={1} title="Make a bot" done={!!t.token}>
            {t.token ? (
              <p>
                @{t.bot} · token {t.token}
              </p>
            ) : (
              <>
                <p>
                  In Telegram, open{' '}
                  <a href="https://t.me/BotFather" target="_blank" rel="noreferrer" className="font-medium text-accent-ink underline">
                    @BotFather
                  </a>
                  , send <span className="font-mono">/newbot</span> and follow it. It answers with a token; paste it here. Foretrade keeps it encrypted and only
                  uses it to write to you.
                </p>
                <form
                  className="mt-3 flex flex-col gap-2 sm:flex-row sm:items-end"
                  onSubmit={(e) => {
                    e.preventDefault()
                    saveToken()
                  }}
                >
                  <div className="min-w-0 flex-1">
                    <Label htmlFor={`${id}-token`}>Bot token</Label>
                    <Input id={`${id}-token`} type="password" autoComplete="off" className="h-11" placeholder="1234567890:AAH…" value={token} onChange={(e) => setToken(e.target.value)} />
                  </div>
                  <Button type="submit" className="h-11" loading={busy === 'token'} disabled={off || !token.trim()}>
                    Check token
                  </Button>
                </form>
              </>
            )}
          </Step>
          <Step n={2} title="Say hello to it">
            <p>A bot can't write first. Open it and press Start.</p>
            {t.startUrl && (
              <a href={t.startUrl} target="_blank" rel="noreferrer" className={buttonClass('secondary', 'md', 'mt-3 h-11 w-full sm:w-auto')}>
                Open @{t.bot}
              </a>
            )}
          </Step>
          <Step n={3} title="Connect">
            <p>Back here, Foretrade looks for your message and answers it.</p>
            {t.token && (
              <>
                <Button className="mt-3 h-11 w-full sm:w-auto" onClick={find} loading={busy === 'find'} disabled={off}>
                  Find my chat
                </Button>
                {chats && (
                  <div role="status" className="mt-3 space-y-2">
                    {chats.length === 0 ? (
                      <p>Nothing has arrived yet. Press Start in the bot, wait a moment, then look again.</p>
                    ) : (
                      <>
                        <p>These wrote to the bot, but not from the button above. Which one is yours?</p>
                        <div className="flex flex-wrap gap-2">
                          {chats.map((c) => (
                            <Button key={c.id} variant="secondary" className="h-11 max-w-full" loading={busy === `chat ${c.id}`} disabled={off} onClick={() => choose(c.id)}>
                              <span className="truncate">{c.name}</span>
                            </Button>
                          ))}
                        </div>
                      </>
                    )}
                  </div>
                )}
                <details className="group mt-1">
                  <summary className="flex min-h-11 list-none items-center gap-2 [&::-webkit-details-marker]:hidden">
                    <span aria-hidden="true" className="font-mono transition-transform group-open:rotate-90">
                      ›
                    </span>
                    I know the chat ID
                  </summary>
                  <form
                    className="flex flex-col gap-2 pt-1 sm:flex-row sm:items-end"
                    onSubmit={(e) => {
                      e.preventDefault()
                      choose(chatId.trim())
                    }}
                  >
                    <div className="min-w-0 flex-1">
                      <Label htmlFor={`${id}-chat`}>Chat ID</Label>
                      <Input id={`${id}-chat`} autoComplete="off" className="h-11" placeholder="123456789" value={chatId} onChange={(e) => setChatId(e.target.value)} />
                    </div>
                    <Button type="submit" variant="secondary" className="h-11" disabled={off || !chatId.trim()}>
                      Connect
                    </Button>
                  </form>
                </details>
              </>
            )}
          </Step>
        </ol>
      )}
      {t.error && !(t.enabled && channels.health?.telegram.failing) && <p className="text-[13px] text-down [overflow-wrap:anywhere]">Not working: {t.error}</p>}
      {error && <p role="alert" className="text-[13px] text-down">{error}</p>}
      {t.token && (
        <Button variant="secondary" className="h-11" onClick={remove} loading={busy === 'remove'} disabled={off}>
          Remove Telegram bot
        </Button>
      )}
    </section>
  )
}

function Step({ n, title, done, children }: { n: number; title: string; done?: boolean; children: React.ReactNode }) {
  return (
    <li className="flex gap-3">
      <span aria-hidden="true" className="grid size-6 shrink-0 place-items-center rounded-full bg-accent-soft font-mono text-[11.5px] font-semibold text-accent-ink">
        {done ? '✓' : n}
      </span>
      <div className="min-w-0 flex-1 text-[13px] leading-relaxed text-muted">
        <h4 className="text-sm font-medium text-text">
          {title}
          {done && <span className="sr-only"> (done)</span>}
        </h4>
        {children}
      </div>
    </li>
  )
}
