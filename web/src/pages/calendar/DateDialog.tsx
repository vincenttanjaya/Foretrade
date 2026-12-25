import { useEffect, useId, useRef, useState } from 'react'
import { Button } from '../../components/ui/Button'
import { Input, Label, Select } from '../../components/ui/Input'
import { addDays, calendarApi, localDay, type EarningsReport, type Session } from '../../lib/calendar'
import { errorMessage } from '../../lib/errors'

/** "I know the date": the day a company said it reports, typed in by the user, only for themselves. */
export function DateDialog({ report, onClose, onSaved }: { report: EarningsReport; onClose: () => void; onSaved: () => void }) {
  const id = useId()
  const dialog = useRef<HTMLDialogElement>(null)
  const own = report.state === 'yours'
  const [day, setDay] = useState(report.event && own ? report.event.day : '')
  const [session, setSession] = useState<Session>(own && (report.event?.when === 'before' || report.event?.when === 'after') ? report.event.when : '')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  useEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal()
  }, [])

  async function run(work: () => Promise<unknown>) {
    setBusy(true)
    setError('')
    try {
      await work()
      onSaved()
      dialog.current?.close()
    } catch (err) {
      setError(errorMessage(err, "Couldn't save the date."))
      setBusy(false)
    }
  }

  const today = localDay()
  return (
    <dialog ref={dialog} aria-labelledby={`${id}-title`} onClose={onClose}
      className="card m-auto w-[calc(100%-2rem)] max-w-md animate-fade-up p-6 text-text backdrop:bg-[rgb(15_27_45/0.45)] backdrop:backdrop-blur-[2px]">
      <form onSubmit={(e) => { e.preventDefault(); void run(() => calendarApi.setDate(report.symbol, day, session)) }}>
        <h2 id={`${id}-title`} className="font-display text-[22px] leading-tight font-medium">When does {report.name} report?</h2>
        <p className="mt-2 text-[13.5px] leading-relaxed text-muted">Look it up on the company’s investor relations page. Only you see the date; reminders use it. Your “before earnings” rule doesn’t yet.</p>
        <div className="mt-5 grid gap-4 sm:grid-cols-2">
          <div>
            <Label htmlFor={`${id}-day`}>Day, where it is listed</Label>
            <Input id={`${id}-day`} type="date" required min={addDays(today, -1)} max={addDays(today, 365)} value={day} onChange={(e) => setDay(e.target.value)} />
          </div>
          <div>
            <Label htmlFor={`${id}-session`}>Time</Label>
            <Select id={`${id}-session`} value={session} onChange={(e) => setSession(e.target.value as Session)}>
              <option value="">Not known</option>
              <option value="before">Before the market opens</option>
              <option value="after">After it closes</option>
            </Select>
          </div>
        </div>
        {error && <p role="alert" className="mt-4 text-[13px] text-down">{error}</p>}
        <div className="mt-6 flex flex-wrap justify-end gap-2">
          {own && <Button variant="ghost" className="mr-auto" disabled={busy} onClick={() => void run(() => calendarApi.clearDate(report.symbol))}>Remove my date</Button>}
          <Button variant="secondary" disabled={busy} onClick={() => dialog.current?.close()}>Cancel</Button>
          <Button type="submit" loading={busy} disabled={!day}>Save date</Button>
        </div>
      </form>
    </dialog>
  )
}
