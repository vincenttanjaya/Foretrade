import { timeAgo } from '../../lib/format'
import type { ChannelTestResult, NotificationChannel, NotificationChannels } from '../../lib/types'
import { Check, zoneName, type Update } from './DeliverySettings'

const many = (n: number, one: string) => `${n} ${one}${n === 1 ? '' : 's'}`

/** "in 4 min": when the next try is. */
function until(iso: string, now = Date.now()) {
  const min = Math.ceil((new Date(iso).getTime() - now) / 60_000)
  if (!(min > 1)) return 'within a minute'
  return min < 90 ? `in ${min} min` : `in ${Math.round(min / 60)} hours`
}

/** How one channel is doing: when its service last took a message, what went wrong since, and what became of it. */
export function ChannelStatus({ channel, channels }: { channel: NotificationChannel; channels: NotificationChannels }) {
  const h = channels.health?.[channel]
  if (!h) return null
  const devices = channel === 'push' // each device says its own times and errors
  const lost = h.undelivered > 0 && `${many(h.undelivered, 'message')} in the last 14 days did not arrive. The bell has them.`
  return (
    <div className="space-y-1 text-[12.5px] leading-relaxed text-muted">
      {!devices && <p>{h.sentAt ? `Last sent ${timeAgo(h.sentAt)}.` : 'Nothing sent yet.'}</p>}
      {!devices && h.failing && h.error && (
        <p className="text-down [overflow-wrap:anywhere]">
          Not getting through, last tried {timeAgo(h.failedAt)}: {h.error}
        </p>
      )}
      {!devices && !h.failing && h.failedAt && h.error && (
        <p className="[overflow-wrap:anywhere]">
          Last problem {timeAgo(h.failedAt)}: {h.error}
        </p>
      )}
      {h.waiting > 0 && (
        <p>
          {many(h.waiting, 'message')} waiting{h.nextTry ? `. Next try ${until(h.nextTry)}` : ''}.
        </p>
      )}
      {lost && <p>{lost}</p>}
    </div>
  )
}

/** The daily "still running" message: silence means nothing unless something should have been said. */
export function AliveSwitch({ channels, update, disabled }: { channels: NotificationChannels; update: Update; disabled: boolean }) {
  const { alive, quiet } = channels
  if (!alive) return null
  const here = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
  return (
    <section aria-label="Daily check" className="border-t border-border pt-4">
      <Check
        checked={alive.enabled}
        disabled={disabled}
        label="Tell me every day that Foretrade is running"
        hint={
          alive.enabled
            ? `One quiet message at ${alive.at} (${zoneName(alive.timeZone)}) with how many positions and alerts it watches. If it doesn't come, Foretrade or its server is down.`
            : 'One quiet message in the morning, on every channel you have on. If it stops coming, you know something is wrong.'
        }
        // Without quiet hours nobody has said where the user is, and 08:00 in UTC is no morning.
        onChange={(on) => update({ alive: on, ...(on && !quiet.enabled ? { quiet: { timeZone: here } } : {}) }, 'alive', on ? 'You will hear every day that Foretrade is running.' : 'The daily message is off.')}
      />
    </section>
  )
}

const NAMES: [keyof ChannelTestResult, string][] = [['push', 'Your devices'], ['telegram', 'Telegram'], ['email', 'Email'], ['lark', 'Lark']]

/** What came of a test, channel by channel. */
export function TestResult({ result }: { result: ChannelTestResult }) {
  const tried = NAMES.filter(([ch]) => (result[ch] ?? 'off') !== 'off')
  const sent = tried.some(([ch]) => result[ch] === 'sent')
  return (
    <div role="status" aria-label="Test result" className="w-full space-y-1 text-[13px] text-muted">
      <ul className="space-y-1">
        {tried.map(([ch, name]) => (
          <li key={ch} className="[overflow-wrap:anywhere]">
            <span className="font-medium text-text">{name}:</span> <span className={result[ch] === 'sent' ? '' : 'text-down'}>{result[ch] === 'sent' ? 'sent' : result[ch]}</span>
          </li>
        ))}
      </ul>
      {sent && <p>Sent means its service took the message. If nothing shows up within a minute, look at the notification settings of the phone or app.</p>}
    </div>
  )
}
