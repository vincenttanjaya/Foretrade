import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { AssetIcon } from '../../../components/ui/AssetIcon'
import { Badge } from '../../../components/ui/Badge'
import { Button, buttonClass } from '../../../components/ui/Button'
import { EmptyState } from '../../../components/ui/EmptyState'
import { IconAlert, IconArrowRight } from '../../../components/ui/icons'
import { Input, Label, Textarea } from '../../../components/ui/Input'
import { Skeleton, Spinner } from '../../../components/ui/Spinner'
import { ApiError } from '../../../lib/api'
import { useAuth } from '../../../lib/auth'
import { cx } from '../../../lib/cx'
import { errorMessage } from '../../../lib/errors'
import { timeAgo } from '../../../lib/format'
import { inDays, MAX_AHEAD, MAX_WORDS, OUTCOME_LABEL, REVIEW_DAYS, reasonsApi, type Figure, type Reason, type ReasonFact, type ReasonOutcome } from '../../../lib/reasons'
import { usePoll } from '../../../lib/usePoll'
import { fmtDay } from '../../../lib/value'
import { Confirm, Dialog, Problem } from '../../live/Dialog'
import { PartAnswer, QUESTIONS } from '../parts'
import { Condition, Origin, State } from './parts'

/** "/ideas/reasons/:id": one reason, then and now, and what the user does about it. */
export function ReasonPage() {
  const id = useParams().id ?? ''
  const navigate = useNavigate()
  const [got, setGot] = useState<Reason | null>(null)
  const [error, setError] = useState<{ id: string; missing: boolean; text: string } | null>(null)
  const [attempt, setAttempt] = useState(0)
  const [ask, setAsk] = useState<'review' | 'close' | 'delete' | null>(null)

  useEffect(() => {
    const ctrl = new AbortController()
    setError(null)
    reasonsApi.one(id, ctrl.signal).then(({ reason }) => setGot(reason), (err) => {
      if (!ctrl.signal.aborted) setError({ id, missing: err instanceof ApiError && err.status === 404, text: errorMessage(err, "Couldn't load this reason.") })
    })
    return () => ctrl.abort()
  }, [id, attempt])

  const r = got?.id === id ? got : null
  const back = <Link to="/ideas/reasons" className="inline-flex min-h-11 items-center text-[13.5px] text-muted hover:text-text">← My reasons</Link>
  if (!r)
    return (
      <div className="mx-auto max-w-4xl px-4 py-6 md:px-8 md:py-8" aria-busy={!error}>
        {back}
        <h1 className="sr-only">My reason</h1>
        {error?.id === id ? (
          <EmptyState className="mt-4" title={error.missing ? 'There is no such reason.' : "The reason didn't load."} description={error.missing ? 'It may have been deleted.' : error.text}
            action={!error.missing && <Button variant="secondary" className="min-h-11" onClick={() => setAttempt((n) => n + 1)}>Try again</Button>} />
        ) : (
          <div className="mt-2 space-y-4"><Skeleton className="h-40 w-full rounded-[14px]" /><Skeleton className="h-72 w-full rounded-[14px]" /></div>
        )}
      </div>
    )

  const c = r.check
  return (
    <div className="mx-auto max-w-4xl px-4 py-6 md:px-8 md:py-8">
      {back}
      <header className="mt-1 flex min-w-0 items-center gap-3.5">
        <AssetIcon symbol={r.symbol} name={r.name} size={44} />
        <div className="min-w-0">
          <h1 className="font-display text-[28px] leading-[1.1] font-medium tracking-[-0.015em] text-text md:text-[36px]">{r.name}</h1>
          <p className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-[13.5px] text-muted">
            {r.symbol} · saved {fmtDay(r.savedAt)} <Origin reason={r} />
          </p>
        </div>
      </header>

      <section className="card mt-5 p-5" aria-labelledby="state">
        <h2 id="state" className="label">{r.closedAt ? `How it stood when you closed it, ${fmtDay(r.closedAt)}` : 'Is my reason still true?'}</h2>
        <div className="mt-3 flex flex-wrap items-center gap-2"><State state={c.state} large />{r.due && <Badge tone="accent">Time to look</Badge>}</div>
        <p className="mt-3 text-[16px] leading-relaxed text-text">{c.headline}</p>
        {c.why.length > 0 && (
          <ul className="mt-2 space-y-1 text-[14px] leading-relaxed text-muted">
            {c.why.map((w) => <li key={w} className="flex gap-2.5"><span aria-hidden="true" className="mt-[10px] size-1 shrink-0 rounded-full bg-muted" /><span className="min-w-0">{w}</span></li>)}
          </ul>
        )}
        <blockquote className="mt-4 border-l-2 border-accent pl-4 text-[15px] leading-relaxed whitespace-pre-wrap text-text [overflow-wrap:anywhere]">{r.words}</blockquote>
        {r.closedAt ? (
          <div className="mt-4 border-t border-border pt-4 text-[14px] leading-relaxed text-text">
            <p className="font-medium">{r.outcome && OUTCOME_LABEL[r.outcome]}</p>
            <p className="mt-1 whitespace-pre-wrap text-muted [overflow-wrap:anywhere]">{r.happened || 'You did not write what happened.'}</p>
          </div>
        ) : (
          <div className="mt-5 border-t border-border pt-4">
            <p className="text-[13.5px] text-muted">
              {r.due ? `You wanted to look at this on ${fmtDay(r.reviewOn)}. Would you still write it today?` : `Foretrade asks you again on ${fmtDay(r.reviewOn)}.`}
              {r.reviewedAt && ` You last looked at it on ${fmtDay(r.reviewedAt)}.`}
            </p>
            <div className="mt-3 flex flex-wrap gap-2">
              <Button variant={r.due ? 'primary' : 'secondary'} className="min-h-11" onClick={() => setAsk('review')}>I looked at it</Button>
              <Button variant="secondary" className="min-h-11" onClick={() => setAsk('close')}>Close it</Button>
              {r.known && <Link to={`/trade/${encodeURIComponent(r.symbol)}`} className={buttonClass('ghost', 'md', 'min-h-11')}>Open chart <IconArrowRight size={16} /></Link>}
            </div>
          </div>
        )}
      </section>

      <section className="card mt-4 p-5" aria-labelledby="wrong-if">
        <h2 id="wrong-if" className="font-display text-[19px] font-medium text-text">I&apos;m wrong if …</h2>
        {c.conditions.length > 0 ? (
          <ul className="mt-1 divide-y divide-border">{c.conditions.map((x) => <Condition key={x.id} condition={x} />)}</ul>
        ) : (
          <p className="mt-2 text-[14px] leading-relaxed text-muted">You named nothing that would prove you wrong{r.company ? ', so only the figures below decide.' : '.'}</p>
        )}
      </section>

      <Facts reason={r} />
      {c.signs.length > 0 && (
        <section className="card mt-4 p-5" aria-labelledby="signs">
          <h2 id="signs" className="font-display text-[19px] font-medium text-text">Warnings that changed</h2>
          <ul className="mt-1 divide-y divide-border">
            {c.signs.map((s) => (
              <li key={s.key} className="py-3 text-[14px] leading-snug">
                <p className="font-medium text-text">{s.label}: {SIGN[s.then]} then, {SIGN[s.now]} now</p>
                <p className="mt-1 text-[13px] leading-relaxed text-muted">{s.text}</p>
              </li>
            ))}
          </ul>
        </section>
      )}
      <InWords reason={r} onReason={setGot} />

      <p className="mt-5 text-[13px] leading-relaxed text-muted">
        Decided by fixed rules from reported accounts and daily closes, not by AI. Expected earnings are not used: no source Foretrade may quote states them. Nothing here is advice.
      </p>
      <Button variant="ghost" className="mt-2 -ml-3 min-h-11" onClick={() => setAsk('delete')}>Delete this reason</Button>

      {ask === 'review' && <Review reason={r} onDone={setGot} onClose={() => setAsk(null)} />}
      {ask === 'close' && <Close reason={r} onDone={setGot} onClose={() => setAsk(null)} />}
      {ask === 'delete' && (
        <Confirm title="Delete this reason?" body="It is gone for good, with the figures kept with it. To keep a record of how it ended, close it instead." action="Delete"
          run={async () => { await reasonsApi.remove(r.id); navigate('/ideas/reasons', { replace: true }) }} onClose={() => setAsk(null)} />
      )}
    </div>
  )
}

const SIGN: Record<string, string> = { raised: 'a warning', clear: 'clear', unknown: 'not known' }

/** Every figure of the save beside today's, each with its own day; an unknown one with the reason under its name. */
function Facts({ reason: r }: { reason: Reason }) {
  const { facts, answers, split } = r.check
  return (
    <section className="card mt-4 p-5" aria-labelledby="facts">
      <h2 id="facts" className="font-display text-[19px] font-medium text-text">Then and now</h2>
      {split !== 1 && <p className="mt-1 text-[13px] leading-relaxed text-muted">Its shares were split since. The old figures per share are shown on today&apos;s shares.</p>}
      <div role="table" aria-label="Then and now" className="mt-3 text-[14px]">
        <div role="row" className={cx(GRID, 'border-b border-border pb-2 text-[12px] text-muted')}>
          <span role="columnheader" className="max-sm:sr-only">Figure</span>
          <span role="columnheader">Then</span>
          <span role="columnheader">Now</span>
          <span role="columnheader" className="text-right">Change</span>
        </div>
        {facts.map((f) => <FactRow key={f.key} fact={f} />)}
      </div>
      {answers.length > 0 && (
        <div className="mt-5 grid gap-5 sm:grid-cols-3">
          {QUESTIONS.map((q) => {
            const a = answers.find((x) => x.key === q.key)
            return a && (
              <div key={q.key}>
                <h3 className="text-[13.5px] font-medium text-text">{q.full}</h3>
                <dl className="mt-1.5 grid grid-cols-2 gap-3"><PartAnswer label="Then" part={a.then} /><PartAnswer label="Now" part={a.now} /></dl>
              </div>
            )
          })}
        </div>
      )}
    </section>
  )
}

// Phones: the figure's name on a line of its own over its three values.
const GRID = 'grid grid-cols-[1fr_1fr_5.25rem] gap-x-2.5 sm:grid-cols-[1.5fr_1fr_1fr_0.8fr]'

function FactRow({ fact: f }: { fact: ReasonFact }) {
  return (
    <div role="row" className={cx(GRID, 'border-b border-border py-3 last:border-b-0')}>
      <span role="rowheader" className="font-medium text-text max-sm:col-span-3 max-sm:mb-1">
        {f.label}
        {[f.then.value == null && `Then: ${f.then.why}`, f.now.value == null && `Now: ${f.now.why}`, f.note].filter(Boolean).map((t) => (
          <span key={String(t)} className="mt-0.5 block text-[12.5px] leading-relaxed font-normal text-muted">{t}</span>
        ))}
      </span>
      <Cell figure={f.then} />
      <Cell figure={f.now} />
      <span role="cell" className={cx('text-right font-medium tabular-nums', f.way === 'worse' ? 'text-down' : f.way === 'better' ? 'text-up' : 'text-muted')}>
        {f.changeText || <span className="font-normal">Unknown</span>}
        {f.way && <span className="block text-[12px] font-normal">{f.way}</span>}
      </span>
    </div>
  )
}

const Cell = ({ figure: f }: { figure: Figure }) => (
  <span role="cell" className="min-w-0 text-text tabular-nums">
    {f.value == null ? <span className="text-muted">Unknown</span> : f.text}
    {f.value != null && f.to && <span className="block text-[12px] text-muted">{fmtDay(f.to)}</span>}
  </span>
)

/** The change in the AI's words: asked for by hand, and only ever about the figures above. */
function InWords({ reason: r, onReason }: { reason: Reason; onReason: (r: Reason) => void }) {
  const { setCredits, refresh } = useAuth()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const running = r.note?.status === 'running'
  const reading = useRef(false)
  usePoll(async () => {
    if (reading.current) return
    reading.current = true
    try {
      const { reason } = await reasonsApi.one(r.id)
      if (reason.note?.status === 'running') return
      onReason(reason)
      if (reason.note?.status === 'failed') await refresh() // the credit came back
    } catch {
      // it is kept on the server: the next poll reads it
    } finally {
      reading.current = false
    }
  }, 3000, running, r.id)

  async function ask() {
    setBusy(true)
    setError('')
    try {
      const res = await reasonsApi.explain(r.id)
      setCredits(res.credits)
      onReason(res.reason)
    } catch (err) {
      setError(errorMessage(err, "Couldn't start it. Nothing was charged."))
    } finally {
      setBusy(false)
    }
  }
  if (!r.canNote && !r.note) return null
  return (
    <section className="card mt-4 p-5" aria-labelledby="in-words">
      <h2 id="in-words" className="font-display text-[19px] font-medium text-text">What changed, in words</h2>
      {running ? (
        <p role="status" className="mt-3 flex items-center gap-2.5 text-[14px] text-text"><Spinner className="size-4 shrink-0" />Writing it. It takes under a minute; you can leave this page.</p>
      ) : r.note?.status === 'failed' ? (
        <p role="alert" className="mt-3 flex gap-2 text-[14px] leading-relaxed text-text"><IconAlert size={16} className="mt-0.5 shrink-0 text-down" />{r.note.text}</p>
      ) : r.note ? (
        <>
          <p className="mt-2 text-[14.5px] leading-relaxed text-text [overflow-wrap:anywhere]">{r.note.text}</p>
          <p className="mt-2 text-[12.5px] text-muted">Written by AI {timeAgo(r.note.at)} from the figures of that moment.</p>
        </>
      ) : (
        <p className="mt-2 max-w-2xl text-[14px] leading-relaxed text-muted">AI can put the change into a few sentences. It only explains the figures above; it cannot change the answer.</p>
      )}
      {!running && r.canNote && (
        <Button variant="secondary" className="mt-4 min-h-11" loading={busy} onClick={ask}>
          {r.note ? 'Write it again' : 'Explain the change'} · {r.noteCost} credit{r.noteCost === 1 ? '' : 's'}
        </Button>
      )}
      <Problem text={error} />
    </section>
  )
}

type Ask = { reason: Reason; onDone: (r: Reason) => void; onClose: () => void }

function Review({ reason: r, onDone, onClose }: Ask) {
  const id = useId()
  const [on, setOn] = useState(() => inDays(REVIEW_DAYS))
  return (
    <AskDialog title="I looked at it" action="Ask me then" onClose={onClose} run={async () => onDone((await reasonsApi.review(r.id, on)).reason)}>
      <p className="mb-4 text-sm leading-relaxed text-muted">Your reason stays as you wrote it. If you see it differently now, close it and write a new one.</p>
      <Label htmlFor={id}>Ask me again on</Label>
      <Input id={id} type="date" required value={on} min={inDays(1)} max={inDays(MAX_AHEAD)} onChange={(e) => setOn(e.target.value)} className="min-h-11 w-44!" />
    </AskDialog>
  )
}

function Close({ reason: r, onDone, onClose }: Ask) {
  const id = useId()
  const [outcome, setOutcome] = useState<ReasonOutcome | ''>('')
  const [happened, setHappened] = useState('')
  return (
    <AskDialog title="Close this reason" action="Close it" onClose={onClose}
      run={async () => {
        if (outcome) onDone((await reasonsApi.close(r.id, outcome, happened)).reason)
      }}>
      <p className="mb-4 text-sm leading-relaxed text-muted">It stays in your record with how it stands today. This does not touch any position.</p>
      <fieldset>
        <legend className="label mb-1">Was your reason right?</legend>
        {(Object.keys(OUTCOME_LABEL) as ReasonOutcome[]).map((o) => (
          <label key={o} className="flex min-h-11 cursor-pointer items-center gap-3 text-[14px] text-text">
            <input type="radio" name={id} checked={outcome === o} onChange={() => setOutcome(o)} required className="size-[18px] accent-accent" />
            {OUTCOME_LABEL[o]}
          </label>
        ))}
        <p className="mt-1 text-[13px] leading-relaxed text-muted">Judge the reason, not the profit: a price can rise for another reason than yours.</p>
      </fieldset>
      <Label htmlFor={`${id}-what`} className="mt-4">What happened?</Label>
      <Textarea id={`${id}-what`} rows={3} maxLength={MAX_WORDS} value={happened} onChange={(e) => setHappened(e.target.value)} className="max-h-60" />
    </AskDialog>
  )
}

function AskDialog({ title, action, run, onClose, children }: { title: string; action: string; run: () => Promise<void>; onClose: () => void; children: ReactNode }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function go(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await run()
      onClose()
    } catch (err) {
      setError(errorMessage(err))
      setBusy(false)
    }
  }
  return (
    <Dialog title={title} onClose={onClose}>
      <form onSubmit={go}>
        {children}
        <Problem text={error} />
        <div className="mt-6 flex justify-end gap-2">
          <Button variant="secondary" className="min-h-11" disabled={busy} onClick={onClose}>Cancel</Button>
          <Button type="submit" className="min-h-11" loading={busy}>{action}</Button>
        </div>
      </form>
    </Dialog>
  )
}
