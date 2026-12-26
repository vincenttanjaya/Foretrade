import { useId, useState } from 'react'
import { Button } from '../../components/ui/Button'
import { Input, Label } from '../../components/ui/Input'
import type { NotificationChannel, NotificationChannels, NotificationTopic, UpdateNotificationChannels } from '../../lib/types'

export type Update = (body: UpdateNotificationChannels, what: string, done: string) => void

const TOPICS: [NotificationTopic, string, string][] = [
  ['positions', 'My positions and stops', 'stop and target hits, liquidations, autopilot and copied fills (paper account), and the position watch (real and paper)'],
  ['alerts', 'Alerts I set', 'price, odds and drawdown alerts, scheduled orders'],
  ['signals', 'Signals', 'strategies you follow, chart script alerts'],
  ['reviews', 'Reviews and briefs', 'scheduled briefs, research, forecast results'],
]

/** What one channel sends, folded away under it: everything or some kinds, and whether many at once come as one. */
export function ChannelChoices({ channel, name, channels, update, disabled }: { channel: NotificationChannel; name: string; channels: NotificationChannels; update: Update; disabled: boolean }) {
  const [warning, setWarning] = useState(false)
  const { topics, digest } = channels.prefs[channel]
  const all = topics.includes('everything')

  function save(next: NotificationTopic[]) {
    setWarning(next.length === 0)
    if (next.length) update({ prefs: { [channel]: { topics: next } } }, `prefs ${channel}`, 'Saved what to send.')
  }

  const summary = all ? 'everything' : TOPICS.filter(([t]) => topics.includes(t)).map(([, label]) => label).join(', ')
  return (
    <details className="group rounded-lg border border-border">
      <summary className="flex min-h-11 list-none items-center gap-2 px-3 py-2 text-[13px] [&::-webkit-details-marker]:hidden">
        <span aria-hidden="true" className="font-mono text-muted transition-transform group-open:rotate-90">
          ›
        </span>
        <span className="text-muted">
          What to send: <span className="font-medium text-text">{summary}</span>
        </span>
      </summary>
      <fieldset disabled={disabled} className="border-t border-border px-3 py-1">
        <legend className="sr-only">What to send: {name}</legend>
        <Check checked={all} onChange={(on) => save(on ? ['everything'] : ['positions', 'alerts'])} label="Everything" />
        {!all &&
          TOPICS.map(([topic, label, hint]) => (
            <Check
              key={topic}
              checked={topics.includes(topic)}
              label={label}
              hint={hint}
              onChange={(on) => save(on ? [...topics, topic] : topics.filter((t) => t !== topic))}
            />
          ))}
        {warning && <p role="alert" className="pb-2 text-[12.5px] text-down">Keep at least one, or turn this off.</p>}
        <div className="border-t border-border">
          <Check
            checked={digest}
            label="Group them when many come at once"
            hint="after three in five minutes the rest arrive as one message; urgent ones always come on their own"
            onChange={(on) => update({ prefs: { [channel]: { digest: on } } }, `prefs ${channel}`, on ? 'Many at once now arrive as one message.' : 'Each notification now arrives on its own.')}
          />
        </div>
      </fieldset>
    </details>
  )
}

export function Check({ checked, onChange, label, hint, disabled }: { checked: boolean; onChange: (on: boolean) => void; label: string; hint?: string; disabled?: boolean }) {
  const id = useId()
  return (
    <div className="relative isolate flex min-h-11 items-start gap-3 py-2.5">
      <input
        id={id}
        type="checkbox"
        className="relative z-1 mt-0.5 size-4 shrink-0 accent-accent"
        checked={checked}
        disabled={disabled}
        aria-describedby={hint && `${id}-hint`}
        onChange={(e) => onChange(e.target.checked)}
      />
      <div className="min-w-0 flex-1 text-sm">
        {/* the whole row takes the tap; the box, above it, its own */}
        <label htmlFor={id} className="block font-medium before:absolute before:inset-0">{label}</label>
        {hint && <p id={`${id}-hint`} className="text-[12.5px] leading-snug text-muted">{hint}</p>}
      </div>
    </div>
  )
}

export const zoneName = (z: string) => z.replace(/_/g, ' ')

/** Quiet hours, one setting for every channel, in the user's own time zone. */
export function QuietHours({ channels, update, disabled }: { channels: NotificationChannels; update: Update; disabled: boolean }) {
  const id = useId()
  const { quiet } = channels
  const [from, setFrom] = useState(quiet.from)
  const [to, setTo] = useState(quiet.to)
  const here = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
  const changed = from !== quiet.from || to !== quiet.to

  return (
    <section aria-label="Quiet hours" className="border-t border-border pt-4">
      <Check
        checked={quiet.enabled}
        disabled={disabled}
        label="Quiet hours"
        hint={
          quiet.enabled
            ? `Nothing arrives from ${quiet.from} to ${quiet.to} (${zoneName(quiet.timeZone)})${quiet.urgentThrough ? ', except urgent ones' : ', not even urgent ones'}. The rest waits until ${quiet.to}.`
            : 'Hold notifications while you sleep, on every channel.'
        }
        onChange={(on) =>
          update({ quiet: on ? { enabled: true, from, to, timeZone: here } : { enabled: false } }, 'quiet', on ? 'Quiet hours are on.' : 'Quiet hours are off.')
        }
      />
      {quiet.enabled && (
        <div className="space-y-2 sm:pl-7">
          <form
            className="flex flex-wrap items-end gap-3"
            onSubmit={(e) => {
              e.preventDefault()
              update({ quiet: { from, to } }, 'quiet', 'Quiet hours saved.')
            }}
          >
            <div>
              <Label htmlFor={`${id}-from`}>From</Label>
              <Input id={`${id}-from`} type="time" required className="h-11 w-32" value={from} onChange={(e) => setFrom(e.target.value)} />
            </div>
            <div>
              <Label htmlFor={`${id}-to`}>To</Label>
              <Input id={`${id}-to`} type="time" required className="h-11 w-32" value={to} onChange={(e) => setTo(e.target.value)} />
            </div>
            {changed && (
              <Button type="submit" className="h-11" disabled={disabled || !from || !to}>
                Save hours
              </Button>
            )}
          </form>
          <Check
            checked={quiet.urgentThrough}
            disabled={disabled}
            label="Urgent gets through"
            hint="a stop loss hit or a liquidation (paper account), or a position close to its liquidation (real and paper)"
            onChange={(on) => update({ quiet: { urgentThrough: on } }, 'quiet', on ? 'Urgent notifications get through quiet hours.' : 'Nothing gets through quiet hours.')}
          />
          {here !== quiet.timeZone && (
            <Button variant="secondary" className="h-11 max-w-full" disabled={disabled} onClick={() => update({ quiet: { timeZone: here } }, 'quiet', `Quiet hours follow ${zoneName(here)} time.`)}>
              <span className="truncate">Use this device's time zone ({zoneName(here)})</span>
            </Button>
          )}
        </div>
      )}
    </section>
  )
}
