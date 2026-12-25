import { useEffect, useEffectEvent, useId, useRef, useState, type FormEvent } from 'react'
import { Button } from '../../components/ui/Button'
import { Input, Label, Textarea } from '../../components/ui/Input'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { FEELINGS, journal, MISTAKES, RATINGS, type JournalTrade, type Note, type NotePatch } from '../../lib/journal'
import { Chips, TOUCH } from './parts'

type Saving = 'idle' | 'busy' | 'saved' | 'failed'
const WAIT = 900 // ms after the last keystroke

/**
 * Saves a trade's note a field at a time: requests run one after another, so an older value never lands last, and a
 * failed one is kept and sent again with the next.
 */
export function useNoteSaver(id: string, onSaved: (t: JournalTrade) => void) {
  const pending = useRef<NotePatch>({})
  const running = useRef(false)
  const [state, setState] = useState<Saving>('idle')
  const [error, setError] = useState('')

  const flush = async () => {
    if (running.current) return
    running.current = true
    setState('busy')
    while (Object.keys(pending.current).length) {
      const patch = pending.current
      pending.current = {}
      try {
        onSaved((await journal.note(id, patch)).trade)
      } catch (err) {
        pending.current = { ...patch, ...pending.current }
        running.current = false
        setError(errorMessage(err, 'Your note could not be saved.'))
        setState('failed')
        return
      }
    }
    running.current = false
    setState('saved')
  }
  const save = (patch: NotePatch) => {
    pending.current = { ...pending.current, ...patch }
    void flush()
  }
  return { save, retry: flush, state, error }
}

const EMPTY: Note = { setup: '', planStop: null, planTarget: null, planStopLate: false, invalidation: '', feeling: '', mistakes: [], rating: '', text: '', skipped: false, updatedAt: '' }

/** The user's own words about a trade: why, the plan, how it felt, what went wrong, and a mark for the decision. */
export function NoteForm({ trade: t, setups, onSaved, onSetups }: { trade: JournalTrade; setups: string[]; onSaved: (t: JournalTrade) => void; onSetups: (setups: string[]) => void }) {
  const uid = useId()
  const [note, setNote] = useState<Note>(t.note ?? EMPTY)
  const { save, retry, state, error } = useNoteSaver(t.id, onSaved)
  const typed = useRef<NotePatch>({})
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const [prices, setPrices] = useState({ planStop: note.planStop?.toString() ?? '', planTarget: note.planTarget?.toString() ?? '' })

  const now = (patch: NotePatch) => {
    setNote((n) => ({ ...n, ...patch }))
    save(patch)
  }
  const send = () => {
    clearTimeout(timer.current)
    if (!Object.keys(typed.current).length) return
    const patch = typed.current
    typed.current = {}
    save(patch)
  }
  const later = (patch: NotePatch) => {
    setNote((n) => ({ ...n, ...patch }))
    typed.current = { ...typed.current, ...patch }
    clearTimeout(timer.current)
    timer.current = setTimeout(send, WAIT)
  }
  const leave = useEffectEvent(send)
  useEffect(() => () => leave(), []) // what was typed last is saved when the page is left

  const price = (field: 'planStop' | 'planTarget', raw: string) => {
    setPrices((p) => ({ ...p, [field]: raw }))
    const v = Number(raw.replace(/[$,\s]/g, ''))
    if (raw.trim() === '') later({ [field]: null })
    else if (Number.isFinite(v) && v > 0) later({ [field]: v })
  }
  const badPrice = (raw: string) => raw.trim() !== '' && !(Number(raw.replace(/[$,\s]/g, '')) > 0)
  const closed = t.status === 'closed'
  // A tag the user has since taken off the list still shows on the trades that carry it.
  const tags = note.setup && !setups.includes(note.setup) ? [...setups, note.setup] : setups

  return (
    <div className="space-y-6">
      <Field title="Why did you take it?">
        <Chips label="Setup" items={tags.map((s) => [s, s] as const)} value={note.setup} onChange={(v) => now({ setup: v as string })} after={<NewTag setups={setups} onAdd={(tag, list) => { onSetups(list); now({ setup: tag }) }} />} />
      </Field>
      <Field title="What was the plan?" hint={closed ? undefined : 'Written before the trade closes, a stop here also sets what one R is, if the trade has no stop of its own.'}>
        <div className="grid grid-cols-2 gap-3 sm:max-w-md">
          {(['planStop', 'planTarget'] as const).map((f) => (
            <div key={f}>
              <Label htmlFor={`${uid}-${f}`}>{f === 'planStop' ? 'Stop price' : 'Target price'}</Label>
              <Input id={`${uid}-${f}`} inputMode="decimal" autoComplete="off" className="h-11 font-mono" value={prices[f]} aria-invalid={badPrice(prices[f]) || undefined} onChange={(e) => price(f, e.target.value)} onBlur={send} />
              {badPrice(prices[f]) && <p className="mt-1 text-[12.5px] text-down">Type a price above zero.</p>}
            </div>
          ))}
        </div>
        {note.planStop != null && (t.note?.planStopLate ?? false) && (
          <p className="mt-2 text-[12.5px] text-muted">You wrote this stop after the trade closed, so it doesn't count towards R.</p>
        )}
        <Label htmlFor={`${uid}-wrong`} className="mt-4">What would prove you wrong</Label>
        <Textarea id={`${uid}-wrong`} rows={2} maxLength={500} value={note.invalidation} onChange={(e) => later({ invalidation: e.target.value })} onBlur={send} placeholder="For example: a daily close below the last low" />
      </Field>
      <Field title="How did you feel?">
        <Chips label="Feeling" items={FEELINGS} value={note.feeling} onChange={(v) => now({ feeling: v as string })} />
      </Field>
      <Field title="Was it a good decision?" hint="Mark the decision, not the result. A good trade can lose and a bad one can win.">
        <Chips label="Rating of the decision" items={RATINGS} value={note.rating} onChange={(v) => now({ rating: v as Note['rating'] })} />
      </Field>
      <Field title="Any mistakes?">
        <Chips label="Mistakes" items={MISTAKES} value={note.mistakes} onChange={(v) => now({ mistakes: v as string[] })} />
      </Field>
      <div>
        <Label htmlFor={`${uid}-text`}>Notes</Label>
        <Textarea id={`${uid}-text`} rows={4} maxLength={4000} value={note.text} onChange={(e) => later({ text: e.target.value })} onBlur={send} placeholder="Anything you want to remember" />
      </div>
      {state === 'failed' ? (
        <div role="alert" className="flex flex-wrap items-center gap-3 text-[13px] text-down">
          {error} What you wrote is still here.
          <Button variant="secondary" size="sm" className={TOUCH} onClick={() => void retry()}>Save again</Button>
        </div>
      ) : (
        <p role="status" className="min-h-5 text-[12.5px] text-muted">{state === 'busy' ? 'Saving…' : state === 'saved' ? 'Saved' : 'Saved as you go.'}</p>
      )}
    </div>
  )
}

function Field({ title, hint, children }: { title: string; hint?: string; children: React.ReactNode }) {
  return (
    <div>
      <h4 className="text-[15px] font-medium text-text">{title}</h4>
      {hint && <p className="mt-0.5 text-[12.5px] leading-relaxed text-muted">{hint}</p>}
      <div className="mt-2.5">{children}</div>
    </div>
  )
}

/** Adds a tag to the user's own list and puts it on the trade. */
function NewTag({ setups, onAdd }: { setups: string[]; onAdd: (tag: string, setups: string[]) => void }) {
  const [open, setOpen] = useState(false)
  const [text, setText] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  if (!open)
    return (
      <button type="button" onClick={() => setOpen(true)} className={cx('rounded-full border border-dashed border-border px-3.5 text-[13px] text-muted hover:border-muted/50 hover:text-text', TOUCH)}>
        + New tag
      </button>
    )
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    const tag = text.trim().replace(/\s+/g, ' ')
    if (!tag) return
    const have = setups.find((s) => s.toLowerCase() === tag.toLowerCase())
    if (have) {
      onAdd(have, setups)
      setOpen(false)
      return
    }
    setBusy(true)
    setError('')
    try {
      const { settings } = await journal.settings() // the prompt switch is saved with the list: keep it as it is
      const saved = (await journal.saveSettings({ ...settings, setups: [...settings.setups, tag] })).settings
      onAdd(tag, saved.setups)
      setOpen(false)
      setText('')
    } catch (err) {
      setError(errorMessage(err, 'The tag could not be added.'))
    } finally {
      setBusy(false)
    }
  }
  return (
    <form onSubmit={submit} className="flex w-full flex-wrap items-center gap-2 sm:w-auto">
      <Input autoFocus aria-label="New setup tag" maxLength={40} value={text} onChange={(e) => setText(e.target.value)} className="h-11 min-w-0 flex-1 sm:w-56 md:h-9" />
      <Button type="submit" size="sm" loading={busy} className={TOUCH}>Add</Button>
      <Button variant="ghost" size="sm" className={TOUCH} onClick={() => setOpen(false)}>Cancel</Button>
      {error && <p role="alert" className="w-full text-[12.5px] text-down">{error}</p>}
    </form>
  )
}
