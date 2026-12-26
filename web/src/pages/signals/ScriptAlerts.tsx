import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { PageHeader } from '../../components/layout/AppShell'
import { useToast } from '../../components/toast'
import { AssetIcon } from '../../components/ui/AssetIcon'
import { Badge, type BadgeTone } from '../../components/ui/Badge'
import { Button, buttonClass } from '../../components/ui/Button'
import { Card, CardHeader } from '../../components/ui/Card'
import { EmptyState } from '../../components/ui/EmptyState'
import { IconAlert, IconInfo, IconSignal } from '../../components/ui/icons'
import { Input, Label, Textarea } from '../../components/ui/Input'
import { Skeleton } from '../../components/ui/Spinner'
import { Tabs } from '../../components/ui/Tabs'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { fmtDate, timeAgo } from '../../lib/format'
import { usePortfolio } from '../../lib/portfolio'
import type { ScriptAlertAddress, ScriptAlertServer, ScriptAlerts, ScriptSignal } from '../../lib/types'
import { usePoll } from '../../lib/usePoll'
import {
  type AlertAction,
  OPENMARKET_MESSAGE_LIMIT,
  reachProblem,
  readable,
  type Sender,
  SENDERS,
  signalFacts,
  signalTitle,
  template,
  ticketSide,
} from './scriptSignals'

const POLL_MS = 15_000
const PAGE = 100
const KEPT = 500 // what the server keeps

/** Focuses a field with its text selected, ready to copy. */
function focusAll(field: HTMLInputElement | null) {
  field?.focus()
  field?.select()
}

/** Copies text, or says how to: browsers give a page on plain http no clipboard. */
function useCopy() {
  const { toast } = useToast()
  return async (text: string, done: string) => {
    try {
      await navigator.clipboard.writeText(text)
      toast(done)
    } catch {
      toast('Could not copy. Select the text and copy it by hand.', 'error')
    }
  }
}

/** "/signals?tab=alerts": the user's private address for chart-script alerts, how to use it, and what arrived. */
export function ScriptAlertsView({ tabs }: { tabs: ReactNode }) {
  const [data, setData] = useState<ScriptAlerts | null>(null)
  const [error, setError] = useState('')
  const [limit, setLimit] = useState(PAGE)
  const [url, setUrl] = useState('') // just made: the only time it can be shown
  const sent = useRef(0) // a slow read answered after a newer one, or after a change, is dropped

  async function load() {
    const n = ++sent.current
    try {
      const next = await api.scriptAlerts(limit)
      if (n !== sent.current) return
      setData(next)
      setError('')
    } catch (err) {
      if (n === sent.current) setError(errorMessage(err, "Couldn't load your script alerts."))
    }
  }
  usePoll(load, POLL_MS, true, limit)
  function setAddress(address: ScriptAlertAddress | null, shown = url) {
    sent.current++
    setData((d) => d && { ...d, address })
    setUrl(shown)
  }

  return (
    <div className="mx-auto max-w-6xl px-4 pt-5 pb-8 md:px-8 md:py-10">
      <PageHeader
        label="Script alerts · your own scripts"
        title="Signals"
        subtitle="Buy, sell and close signals from your chart scripts on OpenMarket or TradingView, also scripts whose code is hidden. Nothing is ordered until you confirm a paper ticket."
        actions={
          error && data ? (
            <span role="status" className="font-mono text-[11px] text-muted">
              Couldn't refresh · retrying
            </span>
          ) : undefined
        }
      />
      {tabs}
      {!data && error ? (
        <EmptyState
          icon={<IconAlert size={20} />}
          title="Couldn't load your script alerts."
          description={error}
          action={
            <Button variant="secondary" onClick={load}>
              Try again
            </Button>
          }
        />
      ) : !data ? (
        <div className="space-y-6" aria-label="Loading" role="status">
          <Skeleton className="h-48 rounded-[14px]" />
          <Skeleton className="h-28 rounded-[14px]" />
        </div>
      ) : (
        <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
          <Setup data={data} url={url} setAddress={setAddress} reload={load} />
          <Received signals={data.signals} more={data.signals.length >= limit && limit < KEPT ? () => setLimit(KEPT) : undefined} hasAddress={!!data.address} />
        </div>
      )}
    </div>
  )
}

function Setup({ data, url, setAddress, reload }: {
  data: ScriptAlerts
  url: string
  setAddress: (address: ScriptAlertAddress | null, url?: string) => void
  reload: () => Promise<void>
}) {
  const id = useId()
  const copy = useCopy()
  const { toast } = useToast()
  const field = useRef<HTMLInputElement>(null)
  const replaced = useRef(false)
  const [sender, setSender] = useState<Sender>('openmarket')
  const [busy, setBusy] = useState<'create' | 'notify' | null>(null)
  const [error, setError] = useState('')
  const [confirm, setConfirm] = useState<'replace' | 'delete' | null>(null)
  const { address, server } = data
  const full = url.startsWith('/') ? window.location.origin + url : url
  useEffect(() => {
    if (full) focusAll(field.current)
  }, [full])

  async function create() {
    const made = await api.createScriptAddress()
    setAddress(made.address, made.url)
  }
  async function run(what: 'create' | 'notify', work: () => Promise<void>, failed: string) {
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

  return (
    <Card>
      <CardHeader label="Set up" title="Your private address" />
      <div className="space-y-5 px-5 pb-5">
        {!address ? (
          <>
            <p className="text-[13px] leading-relaxed text-pretty text-muted">
              Create an address, paste it into an alert, and each alert shows up here as a signal. Only someone who has the address can send you one.
            </p>
            <Button loading={busy === 'create'} onClick={() => run('create', create, 'Could not create your address. Please try again.')}>
              Create my address
            </Button>
          </>
        ) : (
          <>
            {full ? (
              <div>
                <Label htmlFor={`${id}-url`}>Address to paste</Label>
                <div className="flex gap-2">
                  <Input ref={field} id={`${id}-url`} readOnly value={full} aria-describedby={`${id}-url-note`} className="min-w-0 flex-1 font-mono text-[12px]" />
                  <Button variant="secondary" onClick={() => copy(full, 'Address copied')}>
                    Copy address
                  </Button>
                </div>
                <p id={`${id}-url-note`} className="mt-1.5 text-[13px] leading-relaxed text-muted">
                  Copy it now: it is shown only this once. Treat it like a password, because anyone who has it can send you signals.
                </p>
              </div>
            ) : (
              <p className="text-[13px] leading-relaxed text-pretty text-muted">
                You have an address, made {fmtDate(address.createdAt)}. It was shown once, when it was made. If you no longer have it, replace it
                and update your alerts.
              </p>
            )}
            <div className="flex flex-wrap gap-2">
              <Button size="sm" variant="secondary" onClick={() => setConfirm('replace')}>
                Replace address
              </Button>
              <Button size="sm" variant="danger" onClick={() => setConfirm('delete')}>
                Delete address
              </Button>
            </div>
            <div>
              <label className="flex pointer-coarse:min-h-11 items-center gap-3 text-sm font-medium">
                <input
                  type="checkbox"
                  className="size-4 accent-accent"
                  checked={address.notify}
                  disabled={busy != null}
                  onChange={(e) => {
                    const on = e.target.checked
                    void run('notify', async () => {
                      setAddress((await api.updateScriptAddress(on)).address)
                      toast(on ? 'Script alerts notify you.' : 'Script alerts no longer notify you.')
                    }, 'Could not change notifications. Please try again.')
                  }}
                />
                Notify me about signals
              </label>
              <p className="mt-1 pl-7 text-[13px] leading-relaxed text-muted">
                In the bell, and on your phone, Telegram, Lark or email if you turned those on in your account. Up to 10 an hour, then one summary.
              </p>
            </div>
          </>
        )}
        {error && (
          <p role="alert" className="text-[13px] text-down">
            {error}
          </p>
        )}
        <div className="space-y-4 border-t border-border pt-5">
          <Tabs value={sender} onChange={setSender} items={SENDERS} aria-label="Where your script runs" />
          <ServerNotice server={server} sender={sender} />
          <Message key={sender} sender={sender} canTest={!!address} reload={reload} />
        </div>
      </div>
      {confirm === 'replace' && (
        <Confirm
          title="Replace your address?"
          body="The old address stops working at once. Every alert that uses it needs the new one."
          action="Replace address"
          run={async () => {
            await create()
            replaced.current = true
          }}
          failed="Could not replace your address. Please try again."
          onClose={() => {
            setConfirm(null)
            if (replaced.current) focusAll(field.current) // not back to the button: the new address is what to copy
            replaced.current = false
          }}
        />
      )}
      {confirm === 'delete' && (
        <Confirm
          title="Delete your address?"
          body="Alerts sent to it are refused from now on. The signals you already received stay here."
          action="Delete address"
          run={async () => {
            await api.deleteScriptAddress()
            setAddress(null, '')
          }}
          failed="Could not delete your address. Please try again."
          onClose={() => setConfirm(null)}
        />
      )}
    </Card>
  )
}

function ServerNotice({ server, sender }: { server: ScriptAlertServer; sender: Sender }) {
  const problem = reachProblem(server, sender)
  if (!problem) return null
  return (
    <p role="note" className="flex gap-2.5 rounded-lg bg-accent-soft px-3.5 py-3 text-[13px] leading-relaxed text-text">
      <IconInfo size={16} className="mt-0.5 shrink-0 text-accent-ink" />
      <span className="min-w-0 [overflow-wrap:anywhere]">{problem}</span>
    </p>
  )
}

const ACTIONS: Record<Sender, { value: AlertAction; label: string }[]> = {
  openmarket: [
    { value: 'buy', label: 'Buy' },
    { value: 'sell', label: 'Sell' },
    { value: 'close', label: 'Close' },
  ],
  tradingview: [
    { value: 'buy', label: 'Buy' },
    { value: 'sell', label: 'Sell' },
    { value: 'close', label: 'Close' },
    { value: 'strategy', label: 'Strategy' },
  ],
}

/** The message to paste, a test of it, and the sender's steps. */
function Message({ sender, canTest, reload }: { sender: Sender; canTest: boolean; reload: () => Promise<void> }) {
  const id = useId()
  const copy = useCopy()
  const [action, setAction] = useState<AlertAction>('buy')
  const [message, setMessage] = useState(() => template(sender, 'buy'))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [result, setResult] = useState<ScriptSignal | null>(null)
  const change = (text: string) => {
    setMessage(text)
    setResult(null)
    setError('')
  }

  async function test() {
    if (busy) return
    setBusy(true)
    setError('')
    setResult(null)
    try {
      setResult((await api.testScriptAlert(message)).signal)
      await reload()
    } catch (err) {
      setError(errorMessage(err, 'Could not send the test. Please try again.'))
    } finally {
      setBusy(false)
    }
  }

  const long = sender === 'openmarket' && message.length > OPENMARKET_MESSAGE_LIMIT
  return (
    <>
      <div>
        <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
          <Label htmlFor={`${id}-message`} className="mb-0">
            Message to paste
          </Label>
          <Tabs
            size="sm"
            value={action}
            onChange={(a) => {
              setAction(a)
              change(template(sender, a))
            }}
            items={ACTIONS[sender]}
            aria-label="What the alert says"
          />
        </div>
        <Textarea
          id={`${id}-message`}
          rows={3}
          spellCheck={false}
          autoComplete="off"
          value={message}
          onChange={(e) => change(e.target.value)}
          aria-describedby={long ? `${id}-long` : undefined}
          className="max-h-60 font-mono text-[12px] [overflow-wrap:anywhere]"
        />
        {long && (
          <p id={`${id}-long`} className="mt-1.5 text-[13px] text-muted">
            This is {message.length} characters. OpenMarket allows {OPENMARKET_MESSAGE_LIMIT} in a script's alert() message.
          </p>
        )}
        <div className="mt-2.5 flex flex-wrap gap-2">
          <Button size="sm" variant="secondary" onClick={() => copy(message, 'Message copied')}>
            Copy message
          </Button>
          <Button size="sm" variant="secondary" loading={busy} disabled={!canTest || !message.trim()} onClick={test}>
            Send a test
          </Button>
        </div>
        <p className="mt-2 text-[13px] leading-relaxed text-muted">
          {canTest
            ? `A test reads this message as if it came from an NVDA chart.${sender === 'openmarket' ? ' It leaves out the details OpenMarket adds around it.' : ''}`
            : 'Create your address to send a test.'}
        </p>
        <div role="status">
          {result && (
            <p className="mt-2 text-[13px] leading-relaxed">
              <span className="font-medium">{result.status === 'ok' ? `Read as: ${signalTitle(result)}.` : `${signalTitle(result)}.`}</span>{' '}
              {result.status === 'unknown_symbol' && !result.reason ? "That symbol isn't in Foretrade." : result.reason}
            </p>
          )}
        </div>
        {error && (
          <p role="alert" className="mt-2 text-[13px] text-down">
            {error}
          </p>
        )}
      </div>
      <ol className="list-decimal space-y-2 pl-5 text-[13px] leading-relaxed text-pretty text-muted marker:text-text">
        {(sender === 'openmarket' ? OPENMARKET_STEPS : TRADINGVIEW_STEPS).map((step) => (
          <li key={step}>{step}</li>
        ))}
      </ol>
    </>
  )
}

const OPENMARKET_STEPS = [
  'Check in OpenMarket that your plan can send script alerts to a webhook.',
  'Create an alert on your chart or script. Under Notify Via choose Webhook, paste your address, and pick the JSON preset.',
  "Put the message above in the alert's note. In a script you write yourself, it is the message of alert().",
  'Make one alert each for buy, sell and close: a message says one thing.',
  "Send one real alert and check that it arrives here. OpenMarket wraps your message in its own details, whose format it doesn't publish. If the alert shows up as not understood, its full text is there to read and copy. If nothing shows up, the alert's History in OpenMarket says why.",
]
const TRADINGVIEW_STEPS = [
  'Your TradingView plan must include webhooks, and your TradingView account needs two-factor authentication turned on.',
  'Create an alert on your script and paste your address as its webhook URL.',
  'Put the message above in the alert\'s Message box. For a strategy, pick "Strategy": TradingView then fills in buy or sell on each order.',
  "Alerts sent while Foretrade is down are lost: TradingView waits about 3 seconds and doesn't reliably try again.",
  "For anything else about alerts, see TradingView's own help.",
]

function Received({ signals, more, hasAddress }: { signals: ScriptSignal[]; more?: () => void; hasAddress: boolean }) {
  const { portfolio } = usePortfolio()
  return (
    <section aria-labelledby="received-title" className="min-w-0">
      <h2 id="received-title" className="mb-3 font-display text-[22px] font-medium">
        Received
      </h2>
      {signals.length === 0 ? (
        <EmptyState
          icon={<IconSignal size={20} />}
          title="No signals yet"
          description={hasAddress ? 'Send a test, or wait for your first alert. New ones appear here on their own.' : 'Create your address first. Signals sent to it appear here.'}
        />
      ) : (
        <ul className="space-y-3">
          {signals.map((s) => (
            <li key={s.id}>
              <SignalCard signal={s} heldQty={portfolio ? (portfolio.positions.find((p) => p.symbol === s.symbol)?.qty ?? 0) : null} />
            </li>
          ))}
        </ul>
      )}
      {more && (
        <Button variant="secondary" className="mt-4 w-full" onClick={more}>
          Show older signals
        </Button>
      )}
      {signals.length > 0 && <p className="mt-4 text-[12px] leading-relaxed text-muted">Foretrade keeps your newest {KEPT} signals. A signal says what your script saw; Foretrade doesn't check it.</p>}
    </section>
  )
}

const TONE: Record<'buy' | 'sell' | 'close', BadgeTone> = { buy: 'up', sell: 'down', close: 'neutral' }

function SignalCard({ signal: s, heldQty }: { signal: ScriptSignal; heldQty: number | null }) {
  const copy = useCopy()
  const facts = signalFacts(s)
  const side = ticketSide(s.action, heldQty ?? 0)
  const text = readable(s.raw)
  const raw = (
    <>
      {/* Focusable: a long message scrolls, also by keyboard. Untrusted text, rendered as text. */}
      <pre
        tabIndex={0}
        role="region"
        aria-label="Message as received"
        className="mt-2 max-h-64 overflow-auto rounded-lg bg-surface-2 p-3 font-mono text-[11.5px] leading-relaxed [overflow-wrap:anywhere] whitespace-pre-wrap text-text"
      >
        {text}
      </pre>
      <Button size="sm" variant="secondary" className="mt-2" onClick={() => copy(s.raw, 'Message copied')}>
        Copy text
      </Button>
    </>
  )
  return (
    <article aria-label={`${signalTitle(s)}${s.test ? ', test' : ''}`} className="card p-4">
      <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1.5">
        {s.symbol && <AssetIcon symbol={s.symbol} size={22} />}
        {s.status === 'not_understood' ? (
          <span className="font-medium">Not understood</span>
        ) : (
          <>
            {s.action && <Badge tone={TONE[s.action]}>{s.action}</Badge>}
            <span className="min-w-0 font-medium [overflow-wrap:anywhere]">{s.symbol ?? s.ticker}</span>
          </>
        )}
        {s.status === 'unknown_symbol' && <Badge tone="outline">Not in Foretrade</Badge>}
        {s.test && <Badge tone="outline">Test</Badge>}
        {s.count > 1 && (
          <Badge title={`Came ${s.count} times, last ${fmtDate(s.lastAt, { time: true })}`}>
            <span aria-hidden="true">×{s.count}</span>
            <span className="sr-only">{s.count} times</span>
          </Badge>
        )}
        <time dateTime={s.receivedAt} title={fmtDate(s.receivedAt, { time: true })} className="ml-auto font-mono text-[11px] text-muted">
          {timeAgo(s.receivedAt)}
        </time>
      </div>
      {facts && <p className="mt-1.5 font-mono text-[12px] text-muted tabular-nums [overflow-wrap:anywhere]">{facts}</p>}
      {s.note && <p className="mt-1.5 text-[13px] leading-relaxed [overflow-wrap:anywhere]">{s.note}</p>}
      {s.reason && <p className="mt-1.5 text-[13px] leading-relaxed text-muted [overflow-wrap:anywhere]">{s.reason}</p>}
      {s.status === 'not_understood' ? (
        raw
      ) : (
        <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-2">
          {s.symbol && side && (
            <Link to={`/trade/${encodeURIComponent(s.symbol)}?side=${side}`} className={buttonClass('secondary', 'sm')}>
              Open ticket
            </Link>
          )}
          {s.symbol && s.action === 'close' && !side && heldQty != null && <span className="text-[13px] text-muted">You hold no {s.symbol} to close.</span>}
          <details className="min-w-0 basis-full">
            <summary className="tap cursor-pointer text-[13px] text-muted marker:text-muted hover:text-text">Message</summary>
            {raw}
          </details>
        </div>
      )}
    </article>
  )
}

function Confirm({ title, body, action, run, failed, onClose }: {
  title: string
  body: string
  action: string
  run: () => Promise<void>
  failed: string
  onClose: () => void
}) {
  const id = useId()
  const dialog = useRef<HTMLDialogElement>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  useEffect(() => dialog.current?.showModal(), [])

  async function go() {
    setBusy(true)
    setError('')
    try {
      await run()
      dialog.current?.close()
    } catch (err) {
      setError(errorMessage(err, failed))
      setBusy(false)
    }
  }
  return (
    <dialog
      ref={dialog}
      aria-labelledby={`${id}-title`}
      aria-describedby={`${id}-body`}
      onCancel={(e) => busy && e.preventDefault()}
      onClose={onClose}
      className="card m-auto w-[calc(100%-2rem)] max-w-md animate-fade-up p-6 text-text backdrop:bg-[rgb(15_27_45/0.45)] backdrop:backdrop-blur-[2px]"
    >
      <h2 id={`${id}-title`} className="font-display text-2xl leading-tight font-medium">
        {title}
      </h2>
      <p id={`${id}-body`} className="mt-2.5 text-sm leading-relaxed text-muted">
        {body}
      </p>
      {error && (
        <p role="alert" className="mt-3 text-sm text-down">
          {error}
        </p>
      )}
      <div className="mt-6 flex justify-end gap-2">
        <Button variant="secondary" disabled={busy} onClick={() => dialog.current?.close()}>
          Cancel
        </Button>
        <Button variant="danger" loading={busy} onClick={go}>
          {action}
        </Button>
      </div>
    </dialog>
  )
}
