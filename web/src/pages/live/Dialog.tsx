import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { Button } from '../../components/ui/Button'
import { errorMessage } from '../../lib/errors'

const box =
  'card m-auto max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-lg animate-fade-up overflow-y-auto p-5 text-text backdrop:bg-[rgb(15_27_45/0.45)] backdrop:backdrop-blur-[2px] sm:p-6'

/** A modal with a form in it. */
export function Dialog({ title, children, onClose }: { title: string; children: ReactNode; onClose: () => void }) {
  const id = useId()
  const dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => dialog.current?.showModal(), [])
  return (
    <dialog ref={dialog} aria-labelledby={id} onClose={onClose} className={box}>
      <h2 id={id} className="mb-4 font-display text-2xl leading-tight font-medium">
        {title}
      </h2>
      {children}
    </dialog>
  )
}

/** Asks before something that can't be undone. */
export function Confirm({ title, body, action, run, onClose }: {
  title: string
  body: string
  action: string
  run: () => Promise<unknown>
  onClose: () => void
}) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function go() {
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
      <p className="text-sm leading-relaxed text-muted">{body}</p>
      <Problem text={error} />
      <div className="mt-6 flex justify-end gap-2">
        <Button variant="secondary" className="min-h-11" disabled={busy} onClick={onClose}>
          Cancel
        </Button>
        <Button variant="danger" className="min-h-11" loading={busy} onClick={go}>
          {action}
        </Button>
      </div>
    </Dialog>
  )
}

/** A form's error, announced. */
export function Problem({ text }: { text: string }) {
  return text ? (
    <p role="alert" className="mt-3 rounded-lg bg-down/8 px-3 py-2.5 text-sm leading-relaxed text-down">
      {text}
    </p>
  ) : null
}
