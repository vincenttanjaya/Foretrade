import { useRef, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { Badge, type BadgeTone } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { Disclaimer } from '../../components/ui/Disclaimer'
import { IconAlert, IconCheck, IconExternal } from '../../components/ui/icons'
import { Label, Textarea } from '../../components/ui/Input'
import { Spinner } from '../../components/ui/Spinner'
import { useAuth } from '../../lib/auth'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtDate, timeAgo } from '../../lib/format'
import { usePoll } from '../../lib/usePoll'
import { fmtLocal, REVIEW, REVIEW_CREDITS, valueApi, type Claim, type IdeaNote, type IdeaStock, type WhyDown as Note } from '../../lib/value'

const VERDICT: Record<Note['verdict'], { label: string; tone: BadgeTone }> = {
  temporary: { label: 'Looks temporary', tone: 'up' },
  structural: { label: 'Looks structural', tone: 'down' },
  mixed: { label: 'Mixed', tone: 'accent' },
  unclear: { label: 'Unclear', tone: 'neutral' },
}

/** "Why is it down?": one cited note, asked for by hand, kept, and turned into a scheduled thesis review in one tap. */
export function WhyDown({ stock, reviewable, onNote }: { stock: IdeaStock; reviewable: boolean; onNote: (n: IdeaNote) => void }) {
  const { setCredits, refresh } = useAuth()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const note = stock.note
  const running = note?.status === 'running'
  const reading = useRef(false)

  usePoll(
    async () => {
      if (!note || reading.current) return
      reading.current = true
      try {
        const n = await valueApi.note(note.id)
        if (n.status === 'running') return
        onNote(n)
        if (n.refunded) await refresh() // the credits came back
      } catch {
        // the note is kept on the server: the next poll reads it
      } finally {
        reading.current = false
      }
    },
    4000,
    running,
    note?.id,
  )

  async function ask() {
    setBusy(true)
    setError(null)
    try {
      const res = await valueApi.askWhy(stock.symbol)
      setCredits(res.credits)
      onNote(res.note)
    } catch (err) {
      setError(errorMessage(err, "Couldn't start the note. Nothing was charged."))
    } finally {
      setBusy(false)
    }
  }

  const askButton = (
    <Button variant={note ? 'secondary' : 'accent'} className="min-h-11" loading={busy} disabled={!stock.canNote} onClick={ask}>
      {note ? 'Ask again' : 'Ask why it is down'} · {stock.noteCost} credits
    </Button>
  )
  return (
    <section className="card p-5" aria-labelledby="why-down">
      <h2 id="why-down" className="font-display text-[19px] leading-snug font-medium text-text">Why is it down?</h2>
      {!note && (
        <div className="mt-2 space-y-4">
          <p className="max-w-2xl text-[14px] leading-relaxed text-muted">
            AI reads recent news on {stock.name} and says what happened, whether it looks temporary, what would prove you right or
            wrong, and the best case against buying. Every claim names its source, and the numbers are the ones measured here.
          </p>
          {askButton}
        </div>
      )}
      {running && (
        <p role="status" className="mt-3 flex items-center gap-2.5 text-[14px] text-text">
          <Spinner className="size-4 shrink-0" />
          Reading the news and writing the note. It takes a minute or two; you can leave this page and come back.
        </p>
      )}
      {note?.status === 'failed' && (
        <div className="mt-3 space-y-4">
          <p role="alert" className="flex gap-2 text-[14px] leading-relaxed text-text">
            <IconAlert size={16} className="mt-0.5 shrink-0 text-down" />
            <span>
              {note.error || 'The note could not be written.'} {note.refunded && `Your ${note.credits} credits were returned.`}
            </span>
          </p>
          {askButton}
        </div>
      )}
      {note?.status === 'done' && note.note && (
        <>
          <NoteBody view={note} note={note.note} />
          {reviewable && note.note.thesis.statement && note.note.thesis.invalidation && (
            <Track key={note.id} symbol={stock.symbol} thesis={note.note.thesis} />
          )}
          <div className="mt-5 flex flex-wrap items-center justify-between gap-x-6 gap-y-3 border-t border-border pt-4">
            {askButton}
            <Disclaimer />
          </div>
        </>
      )}
      {error && <p role="alert" className="mt-3 text-[13.5px] text-down">{error}</p>}
    </section>
  )
}

function NoteBody({ view, note }: { view: IdeaNote; note: Note }) {
  const v = VERDICT[note.verdict]
  const cite = (c: Claim) => <Cited claim={c} sources={view.sources} />
  const list = (claims: Claim[]) => (
    <ul className="space-y-2">
      {claims.map((c, i) => <li key={i} className="flex gap-2.5"><span aria-hidden="true" className="mt-[9px] size-1 shrink-0 rounded-full bg-muted" /><span className="min-w-0">{cite(c)}</span></li>)}
    </ul>
  )
  return (
    <div className="mt-2 text-[14px] leading-relaxed text-text [overflow-wrap:anywhere]">
      <p className="text-[12.5px] text-muted">
        Written by AI {timeAgo(view.finishedAt ?? view.createdAt)}, against a price of {fmtLocal(view.price, view.currency)} ({fmtDate(view.priceDate)}).
      </p>
      <div className="mt-4 grid gap-x-10 gap-y-5 md:grid-cols-2">
        <Block title="What happened">{list(note.whatHappened)}</Block>
        <Block title="Temporary or structural?">
          <Badge tone={v.tone}>{v.label}</Badge>
          {note.verdictWhy.text && <p className="mt-2">{cite(note.verdictWhy)}</p>}
        </Block>
        {note.marketFears.length > 0 && <Block title="What the market fears">{list(note.marketFears)}</Block>}
        <Block title="The case against">
          <p>{cite(note.bearCase)}</p>
        </Block>
        {note.provesRight.length > 0 && <Block title="What would prove it right">{list(note.provesRight)}</Block>}
        {note.provesWrong.length > 0 && <Block title="What would prove it wrong">{list(note.provesWrong)}</Block>}
      </div>
      {note.dropped > 0 && (
        <p className="mt-4 text-[12.5px] text-muted">
          {note.dropped} {note.dropped === 1 ? 'claim was' : 'claims were'} left out: no source, or a number that did not match the measured one.
        </p>
      )}
      <details className="mt-3">
        <summary className="flex min-h-11 cursor-pointer items-center text-[13.5px] font-medium text-text">Sources ({view.sources.length})</summary>
        <ol className="space-y-1 text-[13px]">
          {view.sources.map((s, i) => (
            <li key={i} className="flex gap-2">
              <span className="w-5 shrink-0 text-right font-mono text-[11.5px] leading-[1.7] text-muted">{i + 1}</span>
              <span className="min-w-0">
                <a href={s.url} target="_blank" rel="noopener noreferrer nofollow" className="text-text underline underline-offset-2 hover:text-accent-ink">{s.title}</a>
                <span className="text-muted"> · {s.source}{s.publishedAt && `, ${fmtDate(s.publishedAt)}`}{!s.read && ' · summary only'}</span>
              </span>
            </li>
          ))}
        </ol>
      </details>
    </div>
  )
}

const Block = ({ title, children }: { title: string; children: ReactNode }) => (
  <section>
    <h3 className="label mb-2">{title}</h3>
    {children}
  </section>
)

function Cited({ claim, sources }: { claim: Claim; sources: IdeaNote['sources'] }) {
  return (
    <>
      {claim.text}
      {claim.by && <span className="text-muted"> Watch: {claim.by}.</span>}
      {claim.sources.map((n) => {
        const s = sources[n - 1]
        return s && (
          <a key={n} href={s.url} target="_blank" rel="noopener noreferrer nofollow" aria-label={`Source ${n}: ${s.title}`} title={s.title}
            className="ml-1 inline-flex items-center gap-0.5 font-mono text-[11.5px] text-accent-ink hover:underline">
            [{n}]<IconExternal size={10} />
          </a>
        )
      })}
    </>
  )
}

const MAX = 300 // docs/API-CONTRACT.md: code points in each thesis field
const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']

/** The note's thesis as a weekly review: editable, and one tap when it is right as written. */
function Track({ symbol, thesis }: { symbol: string; thesis: { statement: string; invalidation: string } }) {
  const [statement, setStatement] = useState(thesis.statement)
  const [invalidation, setInvalidation] = useState(thesis.invalidation)
  const [state, setState] = useState<'idle' | 'busy' | 'done'>('idle')
  const [error, setError] = useState<string | null>(null)
  const ok = [statement, invalidation].every((t) => t.trim() && Array.from(t.trim()).length <= MAX)

  async function track() {
    setState('busy')
    setError(null)
    try {
      await valueApi.review(symbol, { statement: statement.trim(), invalidation: invalidation.trim() })
      setState('done')
    } catch (err) {
      setError(errorMessage(err, "Couldn't start the review."))
      setState('idle')
    }
  }

  const area = (id: string, label: string, value: string, set: (v: string) => void) => {
    const n = Array.from(value.trim()).length
    return (
      <div>
        <Label htmlFor={id}>{label}</Label>
        <Textarea id={id} rows={2} value={value} disabled={state !== 'idle'} aria-invalid={n > MAX || undefined} onChange={(e) => set(e.target.value)} />
        {n > MAX - 40 && <p className={cx('mt-1 text-[12px]', n > MAX ? 'text-down' : 'text-muted')}>{n}/{MAX} characters</p>}
      </div>
    )
  }
  return (
    <section className="mt-5 rounded-xl bg-surface-2 p-4" aria-label="Track this thesis">
      <div className="grid gap-4 md:grid-cols-2">
        {area('thesis-statement', 'Thesis', statement, setStatement)}
        {area('thesis-invalidation', 'It is wrong if', invalidation, setInvalidation)}
      </div>
      {state === 'done' ? (
        <p role="status" className="mt-3 flex min-h-11 flex-wrap items-center gap-x-2 text-[13.5px] text-text">
          <span className="inline-flex items-center gap-1.5"><IconCheck size={15} className="text-up" /> Reviewed every week from now on.</span>
          <Link to="/automations" className="font-medium text-accent-ink underline underline-offset-2">See it in Automations</Link>
        </p>
      ) : (
        <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-2">
          <Button className="min-h-11" loading={state === 'busy'} disabled={!ok} onClick={track}>Track this thesis</Button>
          <p className="min-w-0 flex-1 basis-60 text-[12.5px] leading-relaxed text-muted">
            AI checks it against new evidence every {DAYS[REVIEW.weekday]} at {REVIEW.at} UTC and tells you when the answer changes. {REVIEW_CREDITS} AI credits per run; it never trades.
          </p>
        </div>
      )}
      {error && <p role="alert" className="mt-2 text-[13.5px] text-down">{error}</p>}
    </section>
  )
}
