// Strategies read from a pasted chart script (Pine or wrun): the help beside the box, the notes on the result,
// and the present signal every strategy page shows.
import { useState, type ReactNode } from 'react'
import { useToast } from '../../components/toast'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { Card, CardHeader } from '../../components/ui/Card'
import { IconBell } from '../../components/ui/icons'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import type { Strategy, StrategyImport, StrategySignal } from '../../lib/types'

export const MAX_SCRIPT = 40 * 1024 // bytes, as the server counts them

/** Why the script cannot be sent, or null. The server checks the rest: is it a script, in which language. */
export function scriptProblem(script: string): string | null {
  const size = new Blob([script]).size
  if (size <= MAX_SCRIPT) return null
  return `The script is ${Math.ceil(size / 1024)} KB; the limit is ${MAX_SCRIPT / 1024} KB. Remove the parts that only draw (tables, labels, colors) and keep the settings and the buy and sell conditions.`
}

/** Under the box: where the code is, and what an import does and does not copy. */
export function ScriptHelp() {
  return (
    <section aria-labelledby="script-help" className="mt-6 grid gap-6 rounded-xl border border-border bg-surface p-5 text-[13.5px] leading-relaxed text-muted sm:grid-cols-2">
      <div>
        <h2 id="script-help" className="label mb-3">Where to find the code</h2>
        <ol className="list-decimal space-y-1.5 pl-4">
          <li>Open the script's page on TradingView. Only open-source scripts show their code: protected and invite-only ones cannot be imported.</li>
          <li>Open “Source code”, copy all of it and paste it here. A link is not enough.</li>
          <li>For wrun, copy the script from the OpenMarket editor.</li>
        </ol>
      </div>
      <div>
        <h2 className="label mb-3">What carries over</h2>
        <ul className="list-disc space-y-1.5 pl-4">
          <li>The buy and sell signals, with the script's default settings, as rules you can read. The result lists what was simplified.</li>
          <li>Rules read finished bars and fill at the next open, so a mark that appears and vanishes inside a bar is not copied.</li>
          <li>A filter on the 1h, 4h or daily chart, or on a stock index, is kept when it is longer than your bars.</li>
          <li>Drawings, order flow, order books and weekly bars cannot be carried over. If the signals need them, the import says so and costs nothing.</li>
          <li>The script is read, never run. Only its title, author and licence line are kept, and only you see them.</li>
        </ul>
      </div>
    </section>
  )
}

function Notes({ title, items, empty }: { title: string; items: string[]; empty: string }) {
  return (
    <div>
      <h4 className="label mb-2">{title}</h4>
      {items.length ? (
        <ul className="list-disc space-y-1.5 pl-4 text-[14px] leading-relaxed text-text">
          {items.map((x, i) => <li key={i}>{x}</li>)}
        </ul>
      ) : <p className="text-[14px] leading-relaxed text-muted">{empty}</p>}
    </div>
  )
}

/** What the import kept and what it did not, on the strategy's own page. */
export function ImportCard({ from }: { from: StrategyImport }) {
  return (
    <Card className="mt-6" role="region" aria-label="Imported script">
      <CardHeader label="Imported script" title="What came over" actions={<Badge>{from.language === 'pine' ? 'Pine' : 'wrun'}</Badge>} />
      <div className="px-5 pb-5">
        <div className="grid gap-5 sm:grid-cols-2">
          <Notes title="Carried over" items={from.carried ?? []} empty="No signals are listed." />
          <Notes title="Simplified or left out" items={from.left ?? []} empty="Nothing was reported as left out." />
        </div>
        <p className="mt-4 border-t border-border pt-3 text-[12.5px] leading-relaxed text-muted">
          An AI translated the script, so check it: compare the marks on your chart with the trade log below, on the same market and
          interval. Rules read finished bars and fill at the next open.
          {from.license && <> The script's licence line: “{from.license}”</>}
        </p>
      </div>
    </Card>
  )
}

const SIDES: Record<StrategySignal['side'], { word: string; tone: 'up' | 'down' | 'neutral' }> = {
  long: { word: 'Long', tone: 'up' },
  short: { word: 'Short', tone: 'down' },
  flat: { word: 'Flat', tone: 'neutral' },
}

const minute = (iso: string) => `${iso.slice(0, 16).replace('T', ' ')} UTC`

/** Turns on and off the notification for a change of side. */
function FollowSignal({ s, onChange }: { s: Strategy; onChange: (watching: boolean) => void }) {
  const { toast } = useToast()
  const [busy, setBusy] = useState(false)
  const on = !!s.watching
  async function toggle() {
    setBusy(true)
    try {
      await (on ? api.unwatchStrategy(s.id) : api.watchStrategy(s.id))
      onChange(!on)
      if (!on) toast(`You will hear when ${s.spec.symbol} turns long, short or flat: in the bell, and on your phone, Telegram, Lark or email if you turned those on.`)
    } catch (err) {
      toast(errorMessage(err, 'That did not go through. Please try again.'), 'error')
    } finally {
      setBusy(false)
    }
  }
  return (
    <Button size="sm" variant="secondary" loading={busy} aria-pressed={on} onClick={toggle} className="sm:ml-auto">
      {!busy && <IconBell size={14} className={on ? 'text-accent-ink' : undefined} />}
      {on ? 'Notifying you' : 'Notify me when it changes'}
    </Button>
  )
}

/** Where the saved rules stand after the last closed bar: long, short or flat, and since when. */
export function SignalLine({ s, pilotRunning, onWatching }: { s: Strategy; pilotRunning: boolean; onWatching: (watching: boolean) => void }): ReactNode {
  const sig = s.signal
  if (sig === undefined) return null // older saved payloads
  return (
    <div role="region" aria-label="Signal now" className="card mt-8 flex flex-wrap items-center gap-x-3 gap-y-1.5 px-5 py-4 text-[14px]">
      <span className="label">Signal now</span>
      {sig ? <>
        <Badge tone={SIDES[sig.side].tone}>{SIDES[sig.side].word}</Badge>
        <span className="text-text">
          {sig.since ? <>since <time dateTime={sig.since} className="font-mono text-[13px]">{minute(sig.since)}</time></> : 'for the whole history: no entry has fired'}
        </span>
        <span className="text-[12.5px] text-muted">
          Read on the {s.spec.interval} bar that closed <time dateTime={sig.asOf}>{minute(sig.asOf)}</time>.
          {!pilotRunning && s.community?.mine !== false && ' An autopilot started now begins flat and acts on the next signal.'}
        </span>
      </> : <span className="text-muted">Unavailable: there are not enough candles right now. Reload in a minute.</span>}
      {s.watching !== undefined && (sig || s.watching) && <FollowSignal s={s} onChange={onWatching} />}
    </div>
  )
}
