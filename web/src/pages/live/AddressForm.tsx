import { useId, useState, type FormEvent } from 'react'
import { Button } from '../../components/ui/Button'
import { Input, Label } from '../../components/ui/Input'
import { useToast } from '../../components/toast'
import { errorMessage } from '../../lib/errors'
import { live, SECRET_REFUSAL, secretLike, shortAddress } from '../../lib/live'
import { Problem } from './Dialog'

/** Follow a PopDEX account by its public wallet address. */
export function AddressForm({ onDone }: { onDone: () => void }) {
  const id = useId()
  const { toast } = useToast()
  const [address, setAddress] = useState('')
  const [label, setLabel] = useState('')
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const [more, setMore] = useState<string[]>([]) // the wallet's subaccounts, offered once it is followed

  /** Takes what was typed; a secret is cleared at once, before anything is sent. */
  function type(text: string, set: (s: string) => void) {
    if (secretLike(text)) {
      set('')
      setError(SECRET_REFUSAL)
      return
    }
    set(text)
    setError('')
  }

  async function follow(wallet: string, name: string) {
    setBusy(wallet)
    setError('')
    try {
      const { account, subaccounts } = await live.add({ venue: 'popdex', address: wallet, label: name })
      toast(`Following ${account.label}. Foretrade can read it, and can't trade it.`)
      setAddress('')
      setLabel('')
      const left = more.length ? more.filter((a) => a !== wallet) : subaccounts
      setMore(left)
      if (!left.length) onDone()
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy('')
    }
  }
  function submit(e: FormEvent) {
    e.preventDefault()
    if (/^0x[0-9a-f]{40}$/i.test(address.trim())) return void follow(address.trim(), label)
    setError('A wallet address is 0x followed by 40 characters, 0 to 9 and a to f. Copy it from PopDEX or your wallet.')
  }

  if (more.length)
    return (
      <div>
        <p className="text-sm leading-relaxed">This wallet has subaccounts. Each holds its own positions, so each is followed by itself.</p>
        <ul className="mt-3 space-y-2">
          {more.map((a, i) => (
            <li key={a} className="flex items-center justify-between gap-3">
              <span className="font-mono text-[13px]">{shortAddress(a)}</span>
              <Button variant="secondary" className="min-h-11" loading={busy === a} disabled={!!busy} onClick={() => follow(a, `Subaccount ${i + 1}`)} aria-label={`Follow ${a}`}>
                Follow
              </Button>
            </li>
          ))}
        </ul>
        <Problem text={error} />
        <Button variant="ghost" className="mt-3 min-h-11" disabled={!!busy} onClick={onDone}>
          Done
        </Button>
      </div>
    )
  return (
    <form onSubmit={submit} noValidate>
      <Label htmlFor={`${id}-address`}>Your PopDEX wallet address</Label>
      <Input
        id={`${id}-address`}
        className="h-12 font-mono"
        value={address}
        onChange={(e) => type(e.target.value, setAddress)}
        placeholder="0x…"
        autoComplete="off"
        autoCapitalize="off"
        autoCorrect="off"
        spellCheck={false}
        maxLength={300}
        aria-invalid={!!error || undefined}
        aria-describedby={`${id}-about`}
      />
      <div id={`${id}-about`} className="mt-2 space-y-1.5 text-[13px] leading-relaxed text-muted">
        <p>The address is public: PopDEX shows any account to anyone who knows it. Foretrade's server sends it to PopDEX to read your positions, stops, fills and funding.</p>
        <p>
          <strong className="font-medium text-text">Never enter a private key or a seed phrase</strong>, here or anywhere else. Foretrade does not need one and refuses it.
        </p>
      </div>
      <Label htmlFor={`${id}-label`} className="mt-4">
        Name (optional)
      </Label>
      <Input id={`${id}-label`} className="h-12" value={label} onChange={(e) => type(e.target.value, setLabel)} placeholder="Main account" maxLength={300} autoComplete="off" />
      <Problem text={error} />
      <Button type="submit" size="lg" className="mt-4 w-full" loading={!!busy} disabled={!address.trim()}>
        Follow this account
      </Button>
    </form>
  )
}
