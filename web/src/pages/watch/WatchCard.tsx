// Settings → Position watch: what it speaks up about, and when.
import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { useLocation } from 'react-router'
import { Button } from '../../components/ui/Button'
import { Card, CardHeader } from '../../components/ui/Card'
import { Input } from '../../components/ui/Input'
import { cx } from '../../lib/cx'
import { ApiError } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { positionWatch, watchErrors, type PositionWatch, type WatchedPosition, type WatchSettings } from '../../lib/positionWatch'

const same = (a: WatchSettings, b: WatchSettings) => JSON.stringify(a) === JSON.stringify(b)

/** "Watching 3 positions, 2 real and 1 paper. It can't tell how close 1 of them is to liquidation." */
export function watching(list: WatchedPosition[]) {
  if (!list.length) return 'Nothing is open, so there is nothing to watch.'
  const real = list.filter((w) => w.account === 'real').length
  const paper = list.length - real
  const unseen = list.filter((w) => w.status === 'unseen').length
  const quiet = list.filter((w) => w.snoozedUntil).length
  return (
    (real && paper ? `Watching ${list.length} positions, ${real} real and ${paper} paper.` : `Watching ${list.length} ${real ? 'real' : 'paper'} ${list.length === 1 ? 'position' : 'positions'}.`) +
    (unseen ? ` It can't tell how close ${unseen === list.length && unseen === 1 ? 'it' : `${unseen} of them`} ${unseen === 1 ? 'is' : 'are'} to liquidation.` : '') +
    (quiet ? ` Quiet about ${quiet} for now.` : '')
  )
}

export function WatchCard() {
  const { hash } = useLocation()
  const card = useRef<HTMLDivElement>(null)
  const [data, setData] = useState<PositionWatch | null>(null)
  const [draft, setDraft] = useState<WatchSettings | null>(null)
  const [hidden, setHidden] = useState(false)
  const [turn, setTurn] = useState(0)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)

  useEffect(() => {
    const ctl = new AbortController()
    positionWatch.get(ctl.signal).then(
      (w) => {
        if (ctl.signal.aborted) return
        setData(w)
        setDraft(w.settings)
        setError('')
      },
      (err) => {
        if (ctl.signal.aborted) return
        if (err instanceof ApiError && err.status === 404) setHidden(true) // an API without the watch
        else setError(errorMessage(err, 'The position watch could not be loaded.'))
      },
    )
    return () => ctl.abort()
  }, [turn])
  const loaded = data != null
  useEffect(() => {
    if (loaded && hash === '#position-watch') card.current?.scrollIntoView?.({ block: 'start' })
  }, [loaded, hash])

  if (hidden) return null
  const wrong = draft ? watchErrors(draft) : {}
  const bad = Object.keys(wrong).length > 0
  const dirty = !!data && !!draft && !same(data.settings, draft)
  const change = (patch: Partial<WatchSettings>) => {
    setError('')
    setSaved(false)
    setDraft((d) => d && { ...d, ...patch })
  }

  async function save(e: FormEvent) {
    e.preventDefault()
    if (!draft || saving || bad || !dirty) return
    setSaving(true)
    setError('')
    try {
      const settings = await positionWatch.save(draft)
      setData((d) => d && { ...d, settings })
      setDraft(settings)
      setSaved(true)
    } catch (err) {
      setError(errorMessage(err, 'Your changes could not be saved. Please try again.'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Card id="position-watch" ref={card} className="mt-6 scroll-mt-4">
      <form onSubmit={save} noValidate>
        <CardHeader label="Position watch" title="When a position needs a look" />
        <div className="px-5 pb-4 text-[13px] leading-relaxed text-muted">
          <p>
            Foretrade looks at every open position twice a minute, real and paper, and says each thing once, in the bell and on the channels below. Every message starts with Real or Paper. It never
            places an order.
          </p>
          {data && <p className="mt-2 text-text">{watching(data.positions)}</p>}
        </div>
        {!draft || !data ? (
          <div className="px-5 pb-5 text-[13px] text-muted">
            {error ? (
              <div className="flex flex-wrap items-center justify-between gap-3">
                {error} It keeps watching with your last settings.
                <Button variant="secondary" size="lg" onClick={() => setTurn((n) => n + 1)}>
                  Try again
                </Button>
              </div>
            ) : (
              'Loading…'
            )}
          </div>
        ) : (
          <>
            <ul className="divide-y divide-border border-t border-border">
              <Check
                name="Getting close to liquidation"
                about="Three warnings, each nearer than the last. A normal day is how much that stock usually moves in one, so a wild stock warns earlier. Whichever distance is wider counts. These are urgent, so quiet hours let them through unless you said otherwise."
                on={draft.liquidation.on}
                onChange={(on) => change({ liquidation: { ...draft.liquidation, on } })}
              >
                <ol className="space-y-2.5">
                  {draft.liquidation.steps.map((step, i) => {
                    const which = ['First', 'Second', 'Last'][i]
                    const set = (patch: Partial<typeof step>) => change({ liquidation: { ...draft.liquidation, steps: draft.liquidation.steps.map((s, n) => (n === i ? { ...s, ...patch } : s)) } })
                    return (
                      <li key={i}>
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="w-full sm:w-14">{which}</span>
                          <Num label={`${which} warning, percent away`} value={step.pct} wrong={wrong[`step${i}`]} onChange={(pct) => set({ pct })} />
                          <span>% or</span>
                          <Num label={`${which} warning, normal days away`} value={step.days} wrong={wrong[`step${i}`]} onChange={(days) => set({ days })} />
                          <span>normal {step.days === 1 ? 'day' : 'days'}</span>
                        </div>
                        <Wrong text={wrong[`step${i}`]} />
                      </li>
                    )
                  })}
                </ol>
              </Check>
              <Check name="Leverage without a stop" about="Once a position has had no stop for this long." on={draft.noStop.on} onChange={(on) => change({ noStop: { ...draft.noStop, on } })}>
                <One label="Minutes without a stop" value={draft.noStop.minutes} unit="minutes" wrong={wrong.noStop} onChange={(minutes) => change({ noStop: { ...draft.noStop, minutes } })} />
              </Check>
              <Check name="A stop that can't work" about="It sits beyond the liquidation, so the liquidation comes first." on={draft.stopBeyond.on} onChange={(on) => change({ stopBeyond: { on } })} />
              <Check
                name="A weekend or holiday ahead"
                about="The stock's own exchange is about to close for more than a day while you hold it with leverage. It says how often past closures moved the price as far as your liquidation."
                on={draft.break.on}
                onChange={(on) => change({ break: { ...draft.break, on } })}
              >
                <One label="Hours before the close" value={draft.break.hours} unit="hours before the close" wrong={wrong.break} onChange={(hours) => change({ break: { ...draft.break, hours } })} />
              </Check>
              <Check
                name="Results coming up"
                about="A company you hold reports soon. Estimated dates are left out."
                on={draft.results.on}
                onChange={(on) => change({ results: { ...draft.results, on } })}
              >
                <One label="Days before results" value={draft.results.days} unit="days before" wrong={wrong.results} onChange={(days) => change({ results: { ...draft.results, days } })} />
              </Check>
              <Check
                name="Funding eats the margin"
                about="What you have paid since it opened, and what a day costs at the current rate."
                on={draft.funding.on}
                onChange={(on) => change({ funding: { ...draft.funding, on } })}
              >
                <div className="space-y-2.5">
                  <One label="Paid so far, percent of the margin" value={draft.funding.marginPct} unit="% of the margin paid so far" wrong={wrong.marginPct} onChange={(marginPct) => change({ funding: { ...draft.funding, marginPct } })} />
                  <One label="Cost a day, percent of the margin" value={draft.funding.dayPct} unit="% of the margin a day" wrong={wrong.dayPct} onChange={(dayPct) => change({ funding: { ...draft.funding, dayPct } })} />
                </div>
              </Check>
              <Check
                name="The watch can't see a position"
                about="Its price, its leverage or the exchange has been missing for ten minutes, so no warning could reach you."
                on={draft.blind.on}
                onChange={(on) => change({ blind: { on } })}
              />
            </ul>
            {!same(draft, data.defaults) && (
              <div className="border-t border-border px-3 py-2">
                <Button variant="ghost" size="lg" onClick={() => change(data.defaults)}>
                  Use the defaults
                </Button>
              </div>
            )}
            {(dirty || error || saved) && (
              <div className="sticky bottom-0 z-10 flex min-h-16 flex-wrap items-center justify-between gap-3 rounded-b-[14px] border-t border-border bg-surface px-5 py-3">
                <p role="status" className={cx('text-[13px]', error || bad ? 'text-down' : 'text-muted')}>
                  {error || (bad ? 'One of the numbers needs another look.' : dirty ? 'Not saved yet.' : 'Saved. It counts from the next look.')}
                </p>
                {dirty && (
                  <div className="ml-auto flex gap-2">
                    <Button variant="ghost" size="lg" onClick={() => change(data.settings)}>
                      Undo
                    </Button>
                    <Button type="submit" size="lg" loading={saving} disabled={bad}>
                      Save
                    </Button>
                  </div>
                )}
              </div>
            )}
          </>
        )}
      </form>
    </Card>
  )
}

function Check({ name, about, on, onChange, children }: { name: string; about: string; on: boolean; onChange: (on: boolean) => void; children?: ReactNode }) {
  const id = useId()
  return (
    <li className="px-5 py-3">
      <div className="relative isolate flex min-h-11 items-start gap-3 py-2">
        <input
          id={id}
          type="checkbox"
          checked={on}
          aria-describedby={`${id}-about`}
          onChange={(e) => onChange(e.target.checked)}
          className="relative z-1 mt-0.5 size-4 shrink-0 accent-accent"
        />
        <div className="min-w-0 flex-1">
          {/* the whole row takes the tap */}
          <label htmlFor={id} className="block text-[15px] font-medium text-text before:absolute before:inset-0">
            {name}
          </label>
          <p id={`${id}-about`} className="mt-0.5 max-w-xl text-[13px] leading-snug text-muted">
            {about}
          </p>
        </div>
      </div>
      {on && children && <div className="pb-2 pl-7 text-[13px] text-muted">{children}</div>}
    </li>
  )
}

/** Keeps what was typed while it is no number yet. */
function Num({ label, value, wrong, onChange }: { label: string; value: number; wrong?: string; onChange: (n: number) => void }) {
  const [text, setText] = useState(String(value))
  const shown = Object.is(text.trim() === '' ? NaN : Number(text), value) ? text : Number.isNaN(value) ? text : String(value)
  return (
    <div className="w-16 sm:w-20">
      <Input
        type="number"
        inputMode="decimal"
        step="any"
        aria-label={label}
        aria-invalid={wrong ? true : undefined}
        value={shown}
        onChange={(e) => {
          setText(e.target.value)
          onChange(e.target.value.trim() === '' ? NaN : Number(e.target.value))
        }}
        className="h-11 font-mono tabular-nums"
      />
    </div>
  )
}

function One({ label, value, unit, wrong, onChange }: { label: string; value: number; unit: string; wrong?: string; onChange: (n: number) => void }) {
  return (
    <div>
      <div className="flex flex-wrap items-center gap-2">
        <Num label={label} value={value} wrong={wrong} onChange={onChange} />
        <span>{unit}</span>
      </div>
      <Wrong text={wrong} />
    </div>
  )
}

const Wrong = ({ text }: { text?: string }) => (text ? <p className="mt-1.5 text-[12.5px] text-down">{text}</p> : null)
