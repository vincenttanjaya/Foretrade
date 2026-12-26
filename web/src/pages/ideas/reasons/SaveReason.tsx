import { useEffect, useId, useState, type FormEvent, type ReactNode } from 'react'
import { Link } from 'react-router'
import { Button, type ButtonSize, type ButtonVariant } from '../../../components/ui/Button'
import { IconEdit, IconInfo } from '../../../components/ui/icons'
import { Input, Label, Textarea } from '../../../components/ui/Input'
import { Skeleton } from '../../../components/ui/Spinner'
import { Tabs } from '../../../components/ui/Tabs'
import { errorMessage } from '../../../lib/errors'
import { useInstruments } from '../../../lib/instruments'
import { inDays, MAX_AHEAD, MAX_WORDS, REVIEW_DAYS, reasonsApi, type Reason, type ReasonChoice, type ReasonChoices, type ReasonDraft, type ReasonOrigin, type ReasonSide } from '../../../lib/reasons'
import { fmtDay } from '../../../lib/value'
import { Dialog, Problem } from '../../live/Dialog'
import { Fold } from '../parts'
import { State } from './parts'

/**
 * "Save my reason": why the user holds or wants a market, kept with the figures of the moment. With a `symbol` and `side`
 * it is about that idea or position; without a symbol the form asks for one.
 */
export function SaveReason({ symbol, side, origin, label = 'Save my reason', variant = 'secondary', size, className, onSaved }: {
  symbol?: string
  side?: ReasonSide
  origin: ReasonOrigin
  label?: string
  variant?: ButtonVariant
  size?: ButtonSize
  className?: string
  onSaved?: (r: Reason) => void
}) {
  const [open, setOpen] = useState(false)
  return (
    <>
      <Button variant={variant} size={size} className={className} aria-label={symbol && origin !== 'idea' ? `${label} for ${symbol}` : undefined}
        onClick={(e) => { e.stopPropagation(); setOpen(true) }}>
        <IconEdit size={16} /> {label}
      </Button>
      {/* A row that opens on a click must not open from inside its dialog. */}
      {open && <div onClick={(e) => e.stopPropagation()}><ReasonDialog symbol={symbol} side={side} origin={origin} onSaved={onSaved} onClose={() => setOpen(false)} /></div>}
    </>
  )
}

function ReasonDialog({ symbol: given, side: held, origin, onSaved, onClose }: { symbol?: string; side?: ReasonSide; origin: ReasonOrigin; onSaved?: (r: Reason) => void; onClose: () => void }) {
  const [symbol, setSymbol] = useState(given ?? '')
  const [side, setSide] = useState<ReasonSide>(held ?? 'long')
  const [choices, setChoices] = useState<{ of: string; data: ReasonChoices } | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [words, setWords] = useState('')
  const [saved, setSaved] = useState<Reason | null>(null)
  const asked = `${symbol}/${side}`

  useEffect(() => {
    if (!symbol) return
    const ctrl = new AbortController()
    setError('')
    reasonsApi.choices(symbol, side, ctrl.signal).then(
      (data) => setChoices({ of: `${symbol}/${side}`, data }),
      (err) => {
        if (!ctrl.signal.aborted) setError(errorMessage(err, "Couldn't read this market."))
      },
    )
    return () => ctrl.abort()
  }, [symbol, side, attempt])

  const c = choices?.of === asked ? choices.data : null
  if (saved)
    return (
      <Dialog title="Saved" onClose={onClose}>
        <p className="text-sm leading-relaxed text-text">
          Your reason for {saved.name} is kept with today&apos;s figures. Foretrade checks it once a day and tells you when something you named happens, and on {fmtDay(saved.reviewOn)}.
        </p>
        <div className="mt-6 flex flex-wrap items-center justify-end gap-x-5 gap-y-2">
          <Link to={`/ideas/reasons/${saved.id}`} onClick={onClose} className="inline-flex min-h-11 items-center text-[13.5px] font-medium text-accent-ink underline-offset-4 hover:underline">Open it</Link>
          <Button className="min-h-11" onClick={onClose}>Done</Button>
        </div>
      </Dialog>
    )
  return (
    <Dialog title={c && given ? `My reason: ${c.name}` : 'Save my reason'} onClose={onClose}>
      {!given && <Market value={symbol} name={c?.name} onChange={setSymbol} />}
      {!held && origin === 'free' && symbol && (
        <div className="mt-4">
          <Tabs aria-label="Which way" value={side} onChange={setSide} items={[{ value: 'long', label: 'I gain if it rises' }, { value: 'short', label: 'I gain if it falls' }]} />
        </div>
      )}
      {error ? (
        <>
          <Problem text={error} />
          <div className="mt-4 flex justify-end gap-2">
            <Button variant="secondary" className="min-h-11" onClick={onClose}>Cancel</Button>
            <Button className="min-h-11" onClick={() => setAttempt((n) => n + 1)}>Try again</Button>
          </div>
        </>
      ) : !symbol ? null : !c ? (
        <div className="mt-4 space-y-3" aria-busy="true">
          <Skeleton className="h-24 w-full" />
          <Skeleton className="h-40 w-full" />
        </div>
      ) : (
        // The words are kept above, so changing the direction does not lose them; the conditions start again.
        <Form key={asked} choices={c} side={side} origin={origin} words={words} setWords={setWords} onClose={onClose}
          onSaved={(r) => { setSaved(r); onSaved?.(r) }} />
      )}
    </Dialog>
  )
}

/** The market of a free reason: read on Enter, on leaving the field, or with the button. */
function Market({ value, name, onChange }: { value: string; name?: string; onChange: (symbol: string) => void }) {
  const id = useId()
  const { rows } = useInstruments()
  const [text, setText] = useState(value)
  const commit = () => {
    const typed = text.trim().toUpperCase()
    if (!typed) return
    const named = rows.some((r) => r.symbol === typed) || typed.length < 3 ? undefined : rows.find((r) => r.name.toUpperCase().startsWith(typed))
    setText(named?.symbol ?? typed)
    onChange(named?.symbol ?? typed)
  }
  return (
    <form onSubmit={(e: FormEvent) => { e.preventDefault(); commit() }}>
      <Label htmlFor={id}>Market</Label>
      <div className="flex gap-2">
        <Input id={id} list={`${id}-list`} value={text} onChange={(e) => setText(e.target.value)} onBlur={commit} maxLength={40} placeholder="Ticker or name, such as NVDA"
          autoCapitalize="characters" autoComplete="off" spellCheck={false} className="min-h-11 min-w-0 flex-1" />
        {text.trim().toUpperCase() !== value && text.trim() !== '' && <Button type="submit" variant="secondary" className="min-h-11">Use it</Button>}
      </div>
      <datalist id={`${id}-list`}>{rows.map((r) => <option key={r.symbol} value={r.symbol}>{r.name}</option>)}</datalist>
      {name && <p className="mt-1.5 text-[13px] text-muted">{name}</p>}
    </form>
  )
}

function Form({ choices: c, side, origin, words, setWords, onSaved, onClose }: {
  choices: ReasonChoices
  side: ReasonSide
  origin: ReasonOrigin
  words: string
  setWords: (s: string) => void
  onSaved: (r: Reason) => void
  onClose: () => void
}) {
  const id = useId()
  // One entry per ticked line: a kind, or "warning:<key>". The value is what stands in its field.
  const [on, setOn] = useState<Record<string, string>>({})
  const [reviewOn, setReviewOn] = useState(() => inDays(REVIEW_DAYS))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const able = c.conditions.filter((x) => !x.why)
  const unable = c.conditions.filter((x) => x.why)
  const toggle = (key: string, first: string) =>
    setOn((prev) => {
      const next = { ...prev }
      if (key in next) delete next[key]
      else next[key] = first
      return next
    })
  const set = (key: string, value: string) => setOn((prev) => ({ ...prev, [key]: value }))

  async function save(e: FormEvent) {
    e.preventDefault()
    if (!words.trim()) return setError('Write your reason first.')
    const conditions: ReasonDraft['conditions'] = []
    for (const x of able) {
      for (const k of x.keys) if (`warning:${k.key}` in on) conditions.push({ kind: x.kind, key: k.key })
      if (!(x.kind in on)) continue
      const value = on[x.kind].trim()
      if (x.unit === 'date') conditions.push({ kind: x.kind, date: value })
      else if (x.unit === '') conditions.push({ kind: x.kind })
      else if (!(Number(value) > 0)) return setError(`Give a number above zero for “${x.label}”.`)
      else conditions.push({ kind: x.kind, value: Number(value) })
    }
    setBusy(true)
    setError('')
    try {
      onSaved((await reasonsApi.save({ symbol: c.symbol, side, origin, words, reviewOn, conditions })).reason)
    } catch (err) {
      setError(errorMessage(err, "Couldn't save it. Nothing was kept."))
      setBusy(false)
    }
  }

  const row = (key: string, label: string, first: string, extra?: ReactNode) => (
    <li key={key} className="py-1">
      <div className="flex flex-wrap items-center gap-x-2.5">
        <label className="flex min-h-11 min-w-0 grow basis-full cursor-pointer sm:basis-0 items-center gap-3 text-[14px] leading-snug text-text">
          <input type="checkbox" checked={key in on} onChange={() => toggle(key, first)} className="size-[18px] shrink-0 accent-accent" />
          <span className="min-w-0">{label}</span>
        </label>
        {key in on && extra}
      </div>
    </li>
  )
  const field = (x: ReasonChoice) => {
    if (x.unit === '') return null
    if (x.unit === 'date')
      return <Input type="date" aria-label={x.label} value={on.date} min={inDays(1)} max={inDays(MAX_AHEAD)} onChange={(e) => set(x.kind, e.target.value)} className="min-h-11 w-[10.5rem]!" />
    return (
      <span className="flex items-center gap-2">
        <Input type="text" inputMode="decimal" aria-label={`${x.label}, ${x.unit}`} value={on[x.kind]} onChange={(e) => set(x.kind, e.target.value)} className="min-h-11 w-24! text-right font-mono" />
        <span className="w-12 text-[13px] text-muted">{x.unit}</span>
      </span>
    )
  }

  return (
    <form onSubmit={save} className="mt-4 first:mt-0">
      {c.open.length > 0 && (
        <p className="mb-4 flex gap-2 rounded-lg bg-surface-2 px-3 py-2.5 text-[13.5px] leading-relaxed text-text">
          <IconInfo size={16} className="mt-0.5 shrink-0 text-muted" />
          <span>
            You already keep {c.open.length === 1 ? 'a reason' : `${c.open.length} reasons`} for {c.symbol}: <Link to={`/ideas/reasons/${c.open[0].id}`} onClick={onClose} className="font-medium underline underline-offset-2">“{c.open[0].words}”</Link>{' '}
            <State state={c.open[0].state} />
          </span>
        </p>
      )}
      <Label htmlFor={`${id}-words`}>{origin === 'paper' || origin === 'real' ? 'Why do you hold it?' : 'Why do you hold it, or want it?'}</Label>
      <Textarea id={`${id}-words`} rows={4} maxLength={MAX_WORDS} value={words} onChange={(e) => setWords(e.target.value)} className="max-h-72"
        placeholder="In your own words. You can't change it later, so it stays an honest record." />

      <fieldset className="mt-5">
        <legend className="label">I&apos;m wrong if …</legend>
        <p className="mt-1 text-[13px] leading-relaxed text-muted">
          Optional. Checked once a day against the last close{c.company && ' and the reported accounts'}. A falling price alone does not break your reason unless you tick it.
        </p>
        <ul className="mt-1 divide-y divide-border">
          {able.map((x) => x.kind === 'warning'
            ? <li key={x.kind} className="py-1">
                <Fold title={`One of these ${x.keys.length} warnings appears${Object.keys(on).some((k) => k.startsWith('warning:')) ? ` (${Object.keys(on).filter((k) => k.startsWith('warning:')).length} ticked)` : ''}`}>
                  <ul className="pb-1 pl-5">{x.keys.map((k) => row(`warning:${k.key}`, k.label, ''))}</ul>
                </Fold>
              </li>
            : row(x.kind, x.label, x.unit === 'date' ? inDays(REVIEW_DAYS) : x.suggest == null ? '' : String(x.suggest),
                <span className="ml-auto flex flex-wrap items-center justify-end gap-x-3 pb-2 sm:pb-0">
                  {x.now && <span className="text-[12.5px] text-muted">now {x.now}</span>}
                  {field(x)}
                </span>))}
        </ul>
        {unable.length > 0 && (
          <Fold title={`${unable.length} can't be checked for it now`}>
            <ul className="space-y-2 pb-2 pl-5 text-[13px] leading-relaxed text-muted">
              {unable.map((x) => <li key={x.kind}><span className="font-medium text-text">{x.label}:</span> {x.why}</li>)}
            </ul>
          </Fold>
        )}
      </fieldset>

      <div className="mt-4">
        <Label htmlFor={`${id}-review`}>Ask me again on</Label>
        <Input id={`${id}-review`} type="date" required value={reviewOn} min={inDays(1)} max={inDays(MAX_AHEAD)} onChange={(e) => setReviewOn(e.target.value)} className="min-h-11 w-44!" />
      </div>

      <div className="mt-3">
        <Fold title={`What is kept with it (${c.facts.filter((f) => f.value != null).length} figures)`}>
          <dl className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-4 gap-y-1.5 pb-2 pl-5 text-[13px]">
            {c.facts.map((f) => (
              <div key={f.key} className="contents">
                <dt className="text-muted">{f.label}</dt>
                <dd className="max-w-52 text-right text-text">{f.value == null ? <span className="text-muted">Unknown. {f.why}</span> : f.text}</dd>
              </div>
            ))}
          </dl>
        </Fold>
      </div>

      <Problem text={error} />
      <div className="mt-5 flex justify-end gap-2">
        <Button variant="secondary" className="min-h-11" disabled={busy} onClick={onClose}>Cancel</Button>
        <Button type="submit" className="min-h-11" loading={busy}>Save my reason</Button>
      </div>
    </form>
  )
}
