import { useId, useRef, useState, type FormEvent } from 'react'
import { Button } from '../../components/ui/Button'
import { Label, Textarea } from '../../components/ui/Input'
import { Skeleton } from '../../components/ui/Spinner'
import { errorMessage } from '../../lib/errors'
import { journal, useRead, type JournalSettings } from '../../lib/journal'
import { Failed, TOUCH } from './parts'

/** The user's own setup tags, and whether the app asks about a trade after it closes. */
export function SettingsButton() {
  const dialog = useRef<HTMLDialogElement>(null)
  const [open, setOpen] = useState(false)
  return (
    <>
      <Button variant="secondary" className="min-h-11 md:min-h-0" onClick={() => { setOpen(true); dialog.current?.showModal() }}>Journal settings</Button>
      <dialog ref={dialog} aria-label="Journal settings" onClose={() => setOpen(false)} className="card m-auto w-[calc(100%-2rem)] max-w-md animate-fade-up p-6 text-text backdrop:bg-[rgb(15_27_45/0.45)] backdrop:backdrop-blur-[2px]">
        {open && <Form close={() => dialog.current?.close()} />}
      </dialog>
    </>
  )
}

function Form({ close }: { close: () => void }) {
  const read = useRead('settings', (signal) => journal.settings(signal), 'Your settings could not be loaded.')
  if (read.error) return <Failed onRetry={read.reload}>{read.error}</Failed>
  if (!read.value) return <Skeleton className="h-64 w-full" />
  return <Fields settings={read.value.settings} close={close} />
}

function Fields({ settings, close }: { settings: JournalSettings; close: () => void }) {
  const id = useId()
  const [text, setText] = useState(settings.setups.join('\n'))
  const [prompt, setPrompt] = useState(settings.prompt)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await journal.saveSettings({ setups: text.split('\n').map((s) => s.trim()).filter(Boolean), prompt })
      close()
    } catch (err) {
      setError(errorMessage(err, 'Your settings could not be saved.'))
      setBusy(false)
    }
  }
  return (
    <form onSubmit={submit}>
      <h2 className="font-display text-2xl font-medium">Journal settings</h2>
      <Label htmlFor={id} className="mt-5">Your setups, one per line</Label>
      <Textarea id={id} rows={7} className="max-h-72 overflow-y-auto" value={text} onChange={(e) => setText(e.target.value)} />
      <p className="mt-1.5 text-[12.5px] leading-relaxed text-muted">The reasons you take trades, in your own words. Up to 20. Trades already tagged keep their tag.</p>
      <label className="mt-4 flex min-h-11 cursor-pointer items-center gap-3 text-sm">
        <input type="checkbox" className="size-5 accent-[var(--accent)]" checked={prompt} onChange={(e) => setPrompt(e.target.checked)} />
        Ask me three quick questions after I close a trade
      </label>
      {error && <p role="alert" className="mt-2 text-[13px] text-down">{error}</p>}
      <div className="mt-5 flex justify-end gap-2">
        <Button variant="secondary" className={TOUCH} onClick={close}>Cancel</Button>
        <Button type="submit" className={TOUCH} loading={busy}>Save</Button>
      </div>
    </form>
  )
}
