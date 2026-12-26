import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { useToast } from '../../components/toast'
import { Button } from '../../components/ui/Button'
import { Card, CardHeader } from '../../components/ui/Card'
import { IconEye, IconEyeOff } from '../../components/ui/icons'
import { Input, Label } from '../../components/ui/Input'
import { api, ApiError } from '../../lib/api'
import { useAuth } from '../../lib/auth'
import { errorMessage } from '../../lib/errors'
import { thisDevice } from '../../lib/push'
import { AccessTokens } from './AccessTokens'

/** Account → Security: change the password, or sign out every other session. */
export function Security() {
  const { user } = useAuth()
  const [changes, setChanges] = useState(0) // of the password: each ends the access tokens, so their list is read again
  if (!user) return null
  return (
    <Card key={user.id} className="mt-6">
      <CardHeader label="Security" title="Password and sessions" />
      <div className="space-y-5 px-5 pb-5">
        {user.managed ? (
          <p className="text-[13px] leading-relaxed text-muted">
            This account's password is set in the server's environment (<code className="font-mono text-[12px]">.env</code>), so it can't be
            changed here. Whoever runs the server can change it there and restart.
          </p>
        ) : (
          <PasswordForm email={user.email} onChanged={() => setChanges((n) => n + 1)} />
        )}
        <OtherSessions />
        <AccessTokens key={changes} />
      </div>
    </Card>
  )
}

type Field = 'current' | 'next' | 'confirm'
const empty: Record<Field, string> = { current: '', next: '', confirm: '' }

/** The API's rule for a new password (bcrypt's limit): 12..72 bytes, not only spaces. '' = fine. */
function passwordProblem(password: string) {
  const bytes = new TextEncoder().encode(password).length
  if (bytes < 12) return 'Use at least 12 characters.'
  if (bytes > 72) return 'Use at most 72 characters (fewer with accents or emoji).'
  return password.trim() ? '' : "A password can't be only spaces."
}

const sessions = (n: number) => `${n} other ${n === 1 ? 'session' : 'sessions'}`
/** "Notifications ended on 2 other devices." after what ended with them; '' when none did. */
const ended = (devices = 0) => (devices ? ` Notifications ended on ${devices} other ${devices === 1 ? 'device' : 'devices'}.` : '')
/** What a new password and "Sign out other sessions" do to notifications. */
const DEVICES = 'Other phones and browsers also stop getting your notifications, until you sign in there and turn them on again. This one keeps them. Telegram, Lark and email stay as they are.'

function PasswordForm({ email, onChanged }: { email: string; onChanged: () => void }) {
  const form = useRef<HTMLFormElement>(null)
  const [values, setValues] = useState(empty)
  const [errors, setErrors] = useState<Partial<Record<Field | 'form', string>>>({})
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState('')
  const [changes, setChanges] = useState(0)

  /** Shows the errors and moves to the first field that has one. */
  function refuse(found: typeof errors) {
    setErrors(found)
    const first = (Object.keys(empty) as Field[]).find((f) => found[f])
    if (first) form.current?.querySelector<HTMLInputElement>(`[name="${first}"]`)?.focus()
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (busy) return
    setNotice('')
    const { current, next, confirm } = values
    const found = {
      current: current ? '' : 'Enter your current password.',
      next: passwordProblem(next) || (next === current ? 'Choose a password you are not using now.' : ''),
      confirm: confirm === next ? '' : "The two passwords don't match.",
    }
    if (found.current || found.next || found.confirm) return refuse(found)
    setErrors({})
    setBusy(true)
    try {
      const { revoked, devices } = await api.changePassword(current, next, thisDevice())
      setValues(empty)
      setChanges((n) => n + 1)
      onChanged()
      setNotice(`Password changed. You're still signed in here${revoked ? `, and ${sessions(revoked)} ${revoked === 1 ? 'was' : 'were'} signed out` : ''}.${ended(devices)}`)
    } catch (err) {
      const code = err instanceof ApiError ? err.code : ''
      if (code === 'wrong_password') refuse({ current: "That isn't your current password." })
      else if (code === 'rate_limited') refuse({ form: 'Too many attempts. Wait a few minutes, then try again.' })
      else refuse({ form: errorMessage(err, 'Could not change your password. Please try again.') })
    } finally {
      setBusy(false)
    }
  }

  const field = (name: Field) => ({
    name,
    value: values[name],
    error: errors[name],
    onChange: (value: string) => {
      setValues((v) => ({ ...v, [name]: value }))
      setErrors((e) => ({ ...e, [name]: '', form: '' }))
      setNotice('')
    },
  })

  return (
    <form ref={form} onSubmit={submit} noValidate aria-label="Change password" className="space-y-4">
      <p className="text-[13px] leading-relaxed text-muted">Changing your password keeps you signed in here, signs out every other session and removes your access tokens. {DEVICES}</p>
      <input type="email" name="username" autoComplete="username" value={email} readOnly hidden /> {/* tells a password manager which login to update */}
      <div key={changes} className="grid gap-4 md:grid-cols-3"> {/* a new key after a change: shown passwords are hidden again */}
        <PasswordField label="Current password" autoComplete="current-password" {...field('current')} />
        <PasswordField label="New password" autoComplete="new-password" hint="12 to 72 characters." {...field('next')} />
        <PasswordField label="Confirm new password" autoComplete="new-password" {...field('confirm')} />
      </div>
      {errors.form && <p role="alert" className="text-[13px] text-down">{errors.form}</p>}
      {notice && <p role="status" className="text-[13px] text-muted">{notice}</p>}
      <Button type="submit" loading={busy}>
        Change password
      </Button>
    </form>
  )
}

function PasswordField({ label, name, autoComplete, value, error, hint, onChange }: {
  label: string
  name: Field
  autoComplete: 'current-password' | 'new-password'
  value: string
  error?: string
  hint?: string
  onChange: (value: string) => void
}) {
  const id = useId()
  const [shown, setShown] = useState(false)
  const note = error || hint
  return (
    <div>
      <Label htmlFor={id}>{label}</Label>
      <div className="relative">
        <Input
          id={id}
          name={name}
          type={shown ? 'text' : 'password'}
          autoComplete={autoComplete}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          aria-invalid={error ? true : undefined}
          aria-describedby={note ? `${id}-note` : undefined}
          className="pr-11"
        />
        <button
          type="button"
          onClick={() => setShown((s) => !s)}
          aria-label={`${shown ? 'Hide' : 'Show'} ${label.toLowerCase()}`}
          aria-pressed={shown}
          className="absolute top-1/2 right-1 grid size-8 pointer-coarse:right-0 pointer-coarse:size-11 -translate-y-1/2 place-items-center rounded-md text-muted transition-colors hover:bg-surface-2 hover:text-text"
        >
          {shown ? <IconEyeOff size={17} /> : <IconEye size={17} />}
        </button>
      </div>
      {note && (
        <p id={`${id}-note`} role={error ? 'alert' : undefined} className={error ? 'mt-1.5 text-[13px] text-down' : 'mt-1.5 text-[12px] text-muted'}>
          {note}
        </p>
      )}
    </div>
  )
}

function OtherSessions() {
  const { toast } = useToast()
  const id = useId()
  const dialog = useRef<HTMLDialogElement>(null)
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  useEffect(() => {
    if (open) dialog.current?.showModal()
  }, [open])

  async function revoke() {
    setBusy(true)
    setError('')
    try {
      const { revoked, devices } = await api.revokeOtherSessions(thisDevice())
      dialog.current?.close()
      toast((revoked ? `Signed out ${sessions(revoked)}.` : "You weren't signed in anywhere else.") + ended(devices))
    } catch (err) {
      setError(errorMessage(err, 'Could not sign out the other sessions. Please try again.'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <section aria-label="Other sessions" className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-5">
      <p className="max-w-xl text-[13px] leading-relaxed text-pretty text-muted">
        Signed in on a phone, browser or computer you no longer use? End every session but this one.
      </p>
      <Button
        variant="secondary"
        onClick={() => {
          setError('')
          setOpen(true)
        }}
      >
        Sign out other sessions
      </Button>
      {open && (
        <dialog
          ref={dialog}
          aria-labelledby={`${id}-title`}
          aria-describedby={`${id}-body`}
          onCancel={(e) => busy && e.preventDefault()}
          onClose={() => setOpen(false)}
          className="card m-auto w-[calc(100%-2rem)] max-w-md animate-fade-up p-6 text-text backdrop:bg-[rgb(15_27_45/0.45)] backdrop:backdrop-blur-[2px]"
        >
          <div className="label mb-2">Security</div>
          <h2 id={`${id}-title`} className="font-display text-2xl leading-tight font-medium">
            Sign out other sessions?
          </h2>
          <p id={`${id}-body`} className="mt-2.5 text-sm leading-relaxed text-muted">
            Every other browser and device signed in to your account will need the password again. This one stays signed in. {DEVICES}{' '}
            Access tokens keep working too: if you don't recognize one, remove it from your list.
          </p>
          {error && <p role="alert" className="mt-3 text-sm text-down">{error}</p>}
          <div className="mt-6 flex justify-end gap-2">
            <Button variant="secondary" disabled={busy} onClick={() => dialog.current?.close()}>
              Cancel
            </Button>
            <Button variant="danger" loading={busy} onClick={revoke}>
              Sign out others
            </Button>
          </div>
        </dialog>
      )}
    </section>
  )
}
