import { useId, useState, type FormEvent, type ReactNode } from 'react'
import { Button } from '../../components/ui/Button'
import { Input, Label } from '../../components/ui/Input'
import { useToast } from '../../components/toast'
import { errorMessage } from '../../lib/errors'
import { EXCHANGES, live, SECRET_REFUSAL, secretLike, walletSecret, type KeyVenue, type LiveAccount } from '../../lib/live'
import { Problem } from './Dialog'

const B = ({ children }: { children: ReactNode }) => <strong className="font-medium text-text">{children}</strong>

/** What to do at the exchange. From its documentation: the words on its own page can differ a little. */
const STEPS: Record<KeyVenue, ReactNode[]> = {
  binance: [
    <>At Binance, open <B>API Management</B> and create a key. Choose <B>System generated</B>.</>,
    <>Under its restrictions, leave only <B>Enable Reading</B> ticked. Never tick Enable Futures: that also lets a key trade, and Foretrade refuses it.</>,
    <>Choose <B>Restrict access to trusted IPs only</B> and enter the address of the server Foretrade runs on. Then a stolen key works nowhere else.</>,
    <>Copy the API key and the secret key. The secret is shown only once.</>,
  ],
  bitget: [
    <>At Bitget, open <B>API management</B> and create a <B>system-generated</B> key. Choose a passphrase for it, not your password.</>,
    <>Choose <B>Read-only</B>. Tick <B>futures orders</B> and <B>futures holdings</B>. In a unified account they are called <B>UTA management</B> and <B>UTA trade</B>. Leave transfers and withdrawals unticked.</>,
    <>Enter the address of the server Foretrade runs on as the key's <B>IP address</B>. Then a stolen key works nowhere else.</>,
    <>Copy the API key and the secret key. The secret is shown only once.</>,
  ],
}

/** Read an exchange account with a key that can only read; `account` is one that gets another key. */
export function KeyForm({ venue, account, onDone }: { venue: KeyVenue; account?: LiveAccount; onDone: () => void }) {
  const id = useId()
  const { toast } = useToast()
  const [key, setKey] = useState('')
  const [secret, setSecret] = useState('')
  const [passphrase, setPassphrase] = useState('')
  const [label, setLabel] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const name = EXCHANGES[venue]

  /** Takes what was typed; a wallet's secret is cleared at once, before anything is sent. */
  function type(text: string, set: (s: string) => void, isSecret: (s: string) => boolean) {
    const refuse = isSecret(text)
    set(refuse ? '' : text)
    setError(refuse ? SECRET_REFUSAL : '')
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    const body = { key: key.trim(), secret: secret.trim(), ...(venue === 'bitget' && { passphrase: passphrase.trim() }) }
    try {
      const { account: a } = account ? await live.replaceKey(account.id, body) : await live.add({ venue, label, ...body })
      setKey('')
      setSecret('')
      setPassphrase('')
      toast(`${name} says this key can only read. Reading ${a.label} now.`)
      onDone()
    } catch (err) {
      setError(errorMessage(err))
      setBusy(false)
    }
  }

  const field = (title: string, value: string, set: (s: string) => void, hidden: boolean) => (
    <div>
      <Label htmlFor={`${id}-${title}`}>{title}</Label>
      <Input
        id={`${id}-${title}`}
        type={hidden ? 'password' : 'text'}
        className="h-12 font-mono"
        value={value}
        onChange={(e) => type(e.target.value, set, walletSecret)}
        autoComplete="off"
        autoCapitalize="off"
        autoCorrect="off"
        spellCheck={false}
        maxLength={300}
        aria-describedby={`${id}-about`}
      />
    </div>
  )
  return (
    <form onSubmit={submit} noValidate>
      <p id={`${id}-about`} className="text-sm leading-relaxed">
        Foretrade reads your {name} USDT futures with a key that can <B>only read</B>. Before it keeps the key it asks {name} what the key may do, and refuses one that can trade, transfer or withdraw.
      </p>
      <ol className="mt-4 list-decimal space-y-2 pl-5 text-[13px] leading-relaxed text-muted marker:font-medium marker:text-text">
        {STEPS[venue].map((step, i) => (
          <li key={i}>{step}</li>
        ))}
      </ol>
      <p className="mt-2 text-[13px] leading-relaxed text-muted">These steps follow {name}'s documentation. The words on its page can differ a little.</p>
      {venue === 'binance' && (
        <p className="mt-4 rounded-lg bg-surface-2 px-3 py-2.5 text-[13px] leading-relaxed">
          Binance does not say clearly whether such a key shows your futures. Foretrade tries it when you add it and tells you. If it doesn't, bring your trades in from a file.
        </p>
      )}
      <div className="mt-5 space-y-4">
        {field('API key', key, setKey, false)}
        {field('Secret key', secret, setSecret, true)}
        {venue === 'bitget' && field('Passphrase', passphrase, setPassphrase, true)}
        {!account && (
          <div>
            <Label htmlFor={`${id}-label`}>Name (optional)</Label>
            <Input id={`${id}-label`} className="h-12" value={label} onChange={(e) => type(e.target.value, setLabel, secretLike)} placeholder={name} maxLength={300} autoComplete="off" />
          </div>
        )}
      </div>
      <p className="mt-3 text-[13px] leading-relaxed text-muted">
        The key is stored encrypted on your server and never shown again, only its last 4 characters. {account ? 'It replaces the old one.' : 'Removing the account deletes it.'}
      </p>
      <Problem text={error} />
      <Button type="submit" size="lg" className="mt-4 w-full" loading={busy} disabled={!key.trim() || !secret.trim() || (venue === 'bitget' && !passphrase.trim())}>
        Check the key and {account ? 'use it' : 'add the account'}
      </Button>
    </form>
  )
}
