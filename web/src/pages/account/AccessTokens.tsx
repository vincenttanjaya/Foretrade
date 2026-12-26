import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { useLocation } from 'react-router'
import { useToast } from '../../components/toast'
import { Button } from '../../components/ui/Button'
import { Input, Label, Select } from '../../components/ui/Input'
import { errorMessage } from '../../lib/errors'
import { fmtDate, timeAgo } from '../../lib/format'
import { connectAddress, SCOPES, tokensApi, type AccessToken, type TokenScope } from '../../lib/tokens'

const LIFETIMES = [
  [30, '30 days'],
  [90, '90 days'],
  [365, '1 year'],
] as const

/** Tokens that let an assistant in the user's terminal read the desk and trade on paper. A new one is shown once. */
export function AccessTokens() {
  const id = useId()
  const { toast } = useToast()
  const section = useRef<HTMLElement>(null)
  const shown = useRef<HTMLInputElement>(null)
  const [data, setData] = useState<{ tokens: AccessToken[]; max: number } | null>(null)
  const [failed, setFailed] = useState(false)
  const [tries, setTries] = useState(0)
  const [name, setName] = useState('')
  const [scope, setScope] = useState<TokenScope>('read')
  const [days, setDays] = useState(90)
  const [secret, setSecret] = useState('')
  const [asked, setAsked] = useState('') // the token whose removal waits for a yes
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')

  useEffect(() => {
    const stop = new AbortController()
    setFailed(false)
    tokensApi.list(stop.signal).then(setData, () => stop.signal.aborted || setFailed(true))
    return () => stop.abort()
  }, [tries])
  useEffect(() => {
    if (!secret) return
    shown.current?.focus()
    shown.current?.select()
  }, [secret])

  // "/account#access-tokens", from the message about a new one: the page is long and loads late.
  const { hash } = useLocation()
  const loaded = data != null
  useEffect(() => {
    if (loaded && hash === '#access-tokens') section.current?.scrollIntoView?.({ block: 'start' })
  }, [loaded, hash])

  async function create(e: FormEvent) {
    e.preventDefault()
    if (busy) return
    if (!name.trim()) return setError('Give the token a name, such as the computer it is for.')
    setBusy('create')
    setError('')
    try {
      const made = await tokensApi.create({ name: name.trim(), scope, days })
      setData((d) => d && { ...d, tokens: [made.token, ...d.tokens] })
      setSecret(made.secret)
      setName('')
    } catch (err) {
      setError(errorMessage(err, 'Could not create the token. Please try again.'))
    } finally {
      setBusy('')
    }
  }

  async function remove(t: AccessToken) {
    if (busy) return
    setBusy(t.id)
    setError('')
    try {
      await tokensApi.remove(t.id)
      setData((d) => d && { ...d, tokens: d.tokens.filter((x) => x.id !== t.id) })
      setSecret((s) => (s.endsWith(t.hint) ? '' : s))
      toast(`Removed ${t.name}.`)
      section.current?.focus() // its button is gone
    } catch (err) {
      setError(errorMessage(err, 'Could not remove the token. Please try again.'))
    } finally {
      setBusy('')
      setAsked('')
    }
  }

  async function copy(text: string, done: string) {
    try {
      await navigator.clipboard.writeText(text)
      toast(done)
    } catch {
      toast('Could not copy. Select the text and copy it by hand.', 'error')
    }
  }

  const full = !!data && data.tokens.length >= data.max
  return (
    <section ref={section} tabIndex={-1} aria-labelledby={`${id}-title`} className="scroll-mt-20 space-y-4 border-t border-border pt-5 outline-none">
      <div>
        <h4 id={`${id}-title`} className="text-sm font-semibold">
          Access tokens
        </h4>
        <p className="mt-1 max-w-2xl text-[13px] leading-relaxed text-pretty text-muted">
          Use Foretrade from an assistant in your terminal: ask it what needs your attention, or have it size a trade. A token can't sign in
          here and can't place a real order.
        </p>
      </div>

      {secret && (
        <div className="space-y-4 rounded-lg border border-accent/40 bg-surface-2 p-4">
          <div>
            <Label htmlFor={`${id}-secret`}>Your new token</Label>
            <div className="flex flex-col gap-2 sm:flex-row">
              <Input ref={shown} id={`${id}-secret`} readOnly value={secret} aria-describedby={`${id}-secret-note`} className="min-w-0 font-mono text-[12px] sm:flex-1" />
              <Button variant="secondary" className="shrink-0 pointer-coarse:min-h-11" onClick={() => copy(secret, 'Token copied')}>
                Copy token
              </Button>
            </div>
            <p id={`${id}-secret-note`} className="mt-1.5 text-[13px] leading-relaxed text-pretty text-muted">
              Copy it now: it is shown only this once. Treat it like a password, and keep it in an environment variable rather than in a file you share.
            </p>
          </div>
          <div>
            <Label htmlFor={`${id}-address`}>Address to connect to</Label>
            <div className="flex flex-col gap-2 sm:flex-row">
              <Input id={`${id}-address`} readOnly value={connectAddress()} className="min-w-0 font-mono text-[12px] sm:flex-1" />
              <Button variant="secondary" className="shrink-0 pointer-coarse:min-h-11" onClick={() => copy(connectAddress(), 'Address copied')}>
                Copy address
              </Button>
            </div>
          </div>
          <Button size="sm" variant="secondary" className="pointer-coarse:min-h-11" onClick={() => setSecret('')}>
            I have saved it
          </Button>
        </div>
      )}

      {failed ? (
        <div role="alert" className="flex flex-wrap items-center gap-3 text-[13px] text-down">
          Could not load your tokens.
          <Button size="sm" variant="secondary" className="pointer-coarse:min-h-11" onClick={() => setTries((n) => n + 1)}>
            Try again
          </Button>
        </div>
      ) : !data ? (
        <p className="text-[13px] text-muted">Loading your tokens…</p>
      ) : (
        <>
          {data.tokens.length > 0 && (
            <ul aria-label="Your access tokens" className="divide-y divide-border rounded-lg border border-border">
              {data.tokens.map((t) => (
                <li key={t.id} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-3">
                  <div className="min-w-0 flex-1 basis-56">
                    <p className="text-sm font-medium [overflow-wrap:anywhere]">{t.name}</p>
                    <p className="mt-0.5 text-[13px] leading-relaxed text-muted">
                      {SCOPES[t.scope].label} · ends in <span className="font-mono text-[12px]">{t.hint}</span> ·{' '}
                      {t.expired ? <span className="text-down">expired {fmtDate(t.expiresAt)}</span> : `expires ${fmtDate(t.expiresAt)}`} ·{' '}
                      {t.lastUsedAt ? `last used ${timeAgo(t.lastUsedAt)}` : 'never used'}
                    </p>
                  </div>
                  {asked === t.id ? (
                    <div className="flex gap-2">
                      <Button size="sm" variant="secondary" className="pointer-coarse:min-h-11" disabled={!!busy} onClick={() => setAsked('')}>
                        Keep
                      </Button>
                      <Button size="sm" variant="danger" autoFocus className="pointer-coarse:min-h-11" loading={busy === t.id} aria-label={`Yes, remove ${t.name}`} onClick={() => remove(t)}>
                        Yes, remove
                      </Button>
                    </div>
                  ) : (
                    <Button size="sm" variant="secondary" className="pointer-coarse:min-h-11" disabled={!!busy} aria-label={`Remove ${t.name}`} onClick={() => setAsked(t.id)}>
                      Remove
                    </Button>
                  )}
                </li>
              ))}
            </ul>
          )}
          {full ? (
            <p className="text-[13px] text-muted">You have {data.max} tokens, the most you can keep. Remove one to make another.</p>
          ) : (
            <form onSubmit={create} noValidate aria-label="Create an access token" className="space-y-4">
              <div className="grid gap-4 md:grid-cols-3">
                <div>
                  <Label htmlFor={`${id}-name`}>Name</Label>
                  <Input
                    id={`${id}-name`}
                    value={name}
                    maxLength={60}
                    autoComplete="off"
                    placeholder="My laptop"
                    onChange={(e) => {
                      setName(e.target.value)
                      setError('')
                    }}
                  />
                </div>
                <div>
                  <Label htmlFor={`${id}-scope`}>What it can do</Label>
                  <Select id={`${id}-scope`} value={scope} aria-describedby={`${id}-scope-note`} onChange={(e) => setScope(e.target.value as TokenScope)}>
                    {Object.entries(SCOPES).map(([key, s]) => (
                      <option key={key} value={key}>
                        {s.label}
                      </option>
                    ))}
                  </Select>
                </div>
                <div>
                  <Label htmlFor={`${id}-days`}>Ends after</Label>
                  <Select id={`${id}-days`} value={days} onChange={(e) => setDays(Number(e.target.value))}>
                    {LIFETIMES.map(([n, label]) => (
                      <option key={n} value={n}>
                        {label}
                      </option>
                    ))}
                  </Select>
                </div>
              </div>
              <p id={`${id}-scope-note`} className="text-[13px] leading-relaxed text-pretty text-muted">
                {SCOPES[scope].about}
              </p>
              <Button type="submit" variant="secondary" loading={busy === 'create'}>
                Create token
              </Button>
            </form>
          )}
        </>
      )}
      {error && <p role="alert" className="text-[13px] text-down">{error}</p>}
    </section>
  )
}
