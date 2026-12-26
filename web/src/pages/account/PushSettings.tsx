import { useState } from 'react'
import { Button } from '../../components/ui/Button'
import { useAuth } from '../../lib/auth'
import { errorMessage } from '../../lib/errors'
import { timeAgo } from '../../lib/format'
import { enablePush, pushSupport, removeDevice, thisDevice, type PushSupport } from '../../lib/push'
import type { ChannelTestResult, NotificationChannels } from '../../lib/types'

type Props = {
  channels: NotificationChannels
  onChange: (c: NotificationChannels, done?: string) => void
  test: (device: string) => Promise<ChannelTestResult>
}

/** Notifications on this phone or browser: turn on, what stands in the way, and the devices that have them. */
export function PushSettings({ channels, onChange, test }: Props) {
  const { user } = useAuth()
  const { push } = channels
  const [support, setSupport] = useState(pushSupport)
  const [busy, setBusy] = useState<string | null>(null)
  const [error, setError] = useState('')
  const [result, setResult] = useState<{ id: string; text: string } | null>(null)
  const here = push.devices.find((d) => d.id === thisDevice())

  async function run(what: string, work: () => Promise<void>, failed: string) {
    if (busy) return
    setBusy(what)
    setError('')
    setResult(null)
    try {
      await work()
    } catch (err) {
      if (pushSupport() !== 'denied') setError(errorMessage(err, failed)) // else what to do about it shows below
    } finally {
      setSupport(pushSupport()) // the answer to the permission question changes it
      setBusy(null)
    }
  }

  const turnOn = () =>
    run('on', async () => onChange(await enablePush(push.publicKey!, user!.id), 'Notifications are on for this device.'), 'Could not turn notifications on.')

  return (
    <section aria-label="Notifications on this device" className="space-y-3">
      <h3 className="text-sm font-semibold">On your phone and computer</h3>
      {!push.available ? (
        <p className="text-[13px] leading-relaxed text-muted">
          Not set up on this server yet: whoever runs it needs to set <span className="font-mono">SECRET_KEY</span>.
        </p>
      ) : here ? (
        <p className="text-[13px] leading-relaxed text-muted">On for this device. Signing out here turns them off.</p>
      ) : support === 'ok' ? (
        <>
          <p className="text-[13px] leading-relaxed text-muted">They arrive on this device like a message, even with Foretrade closed.</p>
          <Button variant="accent" className="h-11 w-full sm:w-auto" onClick={turnOn} loading={busy === 'on'} disabled={busy != null || !user}>
            Turn on for this device
          </Button>
        </>
      ) : (
        <Blocked why={support} />
      )}

      {push.devices.length > 0 && (
        <ul aria-label="Devices" className="divide-y divide-border rounded-lg border border-border">
          {push.devices.map((d) => (
            <li key={d.id} className="px-3 py-2">
              <div className="flex flex-wrap items-center gap-x-3">
                <div className="min-w-0 flex-1 basis-40 py-1">
                  <p className="text-sm font-medium [overflow-wrap:anywhere]">
                    {d.name}
                    {d.id === here?.id && <span className="ml-2 text-[12px] font-normal text-accent-ink">this device</span>}
                  </p>
                  <p className="text-[12.5px] text-muted">{d.sentAt ? `Last sent ${timeAgo(d.sentAt)}` : `Added ${timeAgo(d.createdAt)}`}</p>
                </div>
                <div className="-mr-2 flex">
                  <Button
                    variant="ghost"
                    className="h-11 px-3"
                    aria-label={`Send a test to ${d.name}`}
                    loading={busy === `test ${d.id}`}
                    disabled={busy != null}
                    onClick={() =>
                      run(`test ${d.id}`, async () => {
                        const { push: sent = 'off' } = await test(d.id)
                        setResult({ id: d.id, text: sent === 'sent' ? 'Sent: the push service took it. If nothing shows up within a minute, look at the notification settings of that device.' : `Not sent: ${sent}` })
                      }, 'Could not send a test.')
                    }
                  >
                    Test
                  </Button>
                  <Button
                    variant="ghost"
                    className="h-11 px-3"
                    aria-label={`Remove ${d.name}`}
                    loading={busy === `remove ${d.id}`}
                    disabled={busy != null}
                    onClick={() => run(`remove ${d.id}`, async () => onChange(await removeDevice(d.id), `Notifications are off for ${d.name}.`), 'Could not remove this device.')}
                  >
                    Remove
                  </Button>
                </div>
              </div>
              {d.error && <p className="pb-1 text-[12.5px] text-down [overflow-wrap:anywhere]">Last message failed{d.failedAt ? ` ${timeAgo(d.failedAt)}` : ''}: {d.error}</p>}
              {result?.id === d.id && <p role="status" className="pb-1 text-[12.5px] text-muted [overflow-wrap:anywhere]">{result.text}</p>}
            </li>
          ))}
        </ul>
      )}
      {error && <p role="alert" className="text-[13px] text-down">{error}</p>}
    </section>
  )
}

function Blocked({ why }: { why: Exclude<PushSupport, 'ok'> }) {
  if (why === 'install') {
    return (
      <div className="rounded-lg bg-surface-2 px-4 py-3 text-[13px] leading-relaxed">
        <p className="font-medium">iPhones and iPads allow notifications only for apps on the Home Screen:</p>
        <ol className="mt-2 list-decimal space-y-1 pl-5 text-muted">
          <li>Open this page in Safari.</li>
          <li>Tap Share (on newer iPhones it is behind the ··· button), then Add to Home Screen.</li>
          <li>Open Foretrade from its new icon and sign in again.</li>
          <li>Come back to Account → Notifications and turn them on.</li>
        </ol>
      </div>
    )
  }
  return (
    <p role="status" className="rounded-lg bg-surface-2 px-4 py-3 text-[13px] leading-relaxed text-muted">
      {why === 'insecure' &&
        'Browsers allow notifications only on a secure address (https://). This page is open over plain http, so ask whoever runs this server to put it behind https. Telegram, below, works either way.'}
      {why === 'denied' &&
        "Notifications are blocked for this site. Allow them in your browser's or phone's settings (site settings → Notifications), then reload this page."}
      {why === 'unsupported' && "This browser can't take notifications. Use a current Chrome, Edge, Firefox or Safari (iPhone: iOS 16.4 or later), or Telegram, below."}
    </p>
  )
}
