import { useId, useState, type FormEvent, type ReactNode } from 'react'
import { Button } from '../../components/ui/Button'
import { Input, Label, Select } from '../../components/ui/Input'
import { Tabs } from '../../components/ui/Tabs'
import { useToast } from '../../components/toast'
import { useAssetsIfAny } from '../../lib/assets'
import { errorMessage } from '../../lib/errors'
import { fmtPrice, fmtUsd } from '../../lib/format'
import { live, SECRET_REFUSAL, secretLike, type LiveAccount, type LivePosition, type LiveSide } from '../../lib/live'
import { Problem } from './Dialog'
import { localInput, typed } from './words'

const text = (n: number | null | undefined) => (n == null ? '' : String(n))

/** A position entered by hand, new or edited. */
export function PositionForm({ accounts, position, onDone }: { accounts: LiveAccount[]; position?: LivePosition; onDone: () => void }) {
  const { toast } = useToast()
  const assets = useAssetsIfAny()
  const own = accounts.filter((a) => a.venue === 'manual')
  const [account, setAccount] = useState(position?.accountId ?? own[0]?.id ?? '')
  const [symbol, setSymbol] = useState(position?.venueSymbol ?? '')
  const [side, setSide] = useState<LiveSide>(position?.side ?? 'long')
  const [f, setF] = useState({
    qty: text(position?.qty), entry: text(position?.entry), leverage: text(position?.leverage), stop: text(position?.stop?.price), target: text(position?.target?.price),
    fees: text(position?.fees), openedAt: localInput(position?.openedAt ?? null),
  })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const set = (k: keyof typeof f) => (v: string) => {
    setF((old) => ({ ...old, [k]: v }))
    setError('')
  }
  const name = symbol.trim().toUpperCase()
  const now = assets?.bySymbol[name]?.price ?? assets?.bySymbol[name.replace(/USD[TC]$/, '')]?.price
  const [qty, entry, leverage] = [typed(f.qty), typed(f.entry), typed(f.leverage)]

  async function submit(e: FormEvent) {
    e.preventDefault()
    const missing = !name ? 'the symbol' : !qty ? 'the size' : !entry ? 'the entry price' : !leverage ? 'the leverage' : ''
    if (missing) return setError(`Fill in ${missing}, as a number above 0.`.replace('the symbol, as a number above 0', 'the symbol'))
    for (const [k, what] of [['stop', 'stop'], ['target', 'target'], ['fees', 'fees']] as const)
      if (f[k].trim() && typed(f[k]) == null) return setError(`The ${what} must be a number.`)
    setBusy(true)
    setError('')
    // The minute shown stands for the exact time it was read from.
    const same = position?.openedAt && f.openedAt === localInput(position.openedAt)
    const body = {
      accountId: account || undefined, symbol: name, side, qty: qty!, entry: entry!, leverage: leverage!, stop: typed(f.stop), target: typed(f.target), fees: typed(f.fees) ?? 0,
      openedAt: same ? position.openedAt! : f.openedAt ? new Date(f.openedAt).toISOString() : undefined,
    }
    try {
      await (position ? live.edit(position.id, body) : live.open(body))
      toast(position ? `${name} updated.` : `${name} is on your list of real positions.`)
      onDone()
    } catch (err) {
      setError(errorMessage(err))
      setBusy(false)
    }
  }

  return (
    <form onSubmit={submit} noValidate>
      <p className="mb-4 text-[13px] leading-relaxed text-muted">
        For a position on any exchange. Copy the numbers from there; Foretrade prices it and estimates the liquidation. It orders nothing.
      </p>
      <div className="grid grid-cols-2 gap-x-3 gap-y-4">
        <Field label="Symbol" wide hint={now ? `Now ${fmtPrice(now)}` : undefined}>
          {(id) => (
            <Input
              id={id} className="h-12 uppercase" value={symbol} placeholder="NVDA" autoComplete="off" autoCapitalize="characters" autoCorrect="off" spellCheck={false} maxLength={300}
              onChange={(e) => {
                const secret = secretLike(e.target.value)
                setSymbol(secret ? '' : e.target.value)
                setError(secret ? SECRET_REFUSAL : '')
              }}
            />
          )}
        </Field>
        <div className="col-span-2">
          <Tabs aria-label="Side" value={side} onChange={setSide} items={[{ value: 'long', label: 'Long' }, { value: 'short', label: 'Short' }]} className="w-full [&>button]:h-11 [&>button]:flex-1" />
        </div>
        <Field label="Size, in units" hint={qty && entry ? `${fmtUsd(qty * entry)} in all` : 'coins or shares'}>{(id) => <Amount id={id} value={f.qty} set={set('qty')} />}</Field>
        <Field label="Entry price">{(id) => <Amount id={id} value={f.entry} set={set('entry')} />}</Field>
        <Field label="Leverage setting" hint={qty && entry && leverage ? `${fmtUsd((qty * entry) / leverage)} margin` : undefined}>{(id) => <Amount id={id} value={f.leverage} set={set('leverage')} placeholder="20" />}</Field>
        <Field label="Fees paid (optional)">{(id) => <Amount id={id} value={f.fees} set={set('fees')} />}</Field>
        <Field label="Stop (optional)">{(id) => <Amount id={id} value={f.stop} set={set('stop')} />}</Field>
        <Field label="Target (optional)">{(id) => <Amount id={id} value={f.target} set={set('target')} />}</Field>
        <Field label="Opened" wide>{(id) => <Input id={id} type="datetime-local" className="h-12" value={f.openedAt} onChange={(e) => set('openedAt')(e.target.value)} />}</Field>
        {!position && own.length > 1 && (
          <Field label="Account" wide>
            {(id) => (
              <Select id={id} className="h-12" value={account} onChange={(e) => setAccount(e.target.value)}>
                {own.map((a) => (
                  <option key={a.id} value={a.id}>
                    {a.label}
                  </option>
                ))}
              </Select>
            )}
          </Field>
        )}
      </div>
      <Problem text={error} />
      <Button type="submit" size="lg" className="mt-5 w-full" loading={busy}>
        {position ? 'Save' : 'Add this position'}
      </Button>
    </form>
  )
}

/** Tells Foretrade that a position entered by hand was closed, whole or in part. */
export function CloseForm({ position: p, onDone }: { position: LivePosition; onDone: () => void }) {
  const { toast } = useToast()
  const [price, setPrice] = useState('')
  const [qty, setQty] = useState(String(p.qty))
  const [fee, setFee] = useState('')
  const [at, setAt] = useState(localInput(null))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [n, size] = [typed(price), typed(qty)]
  const result = n && size ? (n - p.entry) * size * (p.side === 'long' ? 1 : -1) - (typed(fee) ?? 0) : null

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!n) return setError('Fill in the price you closed at.')
    if (!size) return setError('Fill in the size you closed.')
    if (fee.trim() && typed(fee) == null) return setError('The fee must be a number.')
    setBusy(true)
    setError('')
    try {
      const now = at === localInput(null) || !at
      const { realizedPnl } = await live.close(p.id, { price: n, qty: size, fee: typed(fee) ?? 0, at: now ? undefined : new Date(at).toISOString() })
      toast(`${p.symbol} closed, ${fmtUsd(realizedPnl, { sign: true })} before fees.`)
      onDone()
    } catch (err) {
      setError(errorMessage(err))
      setBusy(false)
    }
  }
  return (
    <form onSubmit={submit} noValidate>
      <p className="mb-4 text-[13px] leading-relaxed text-muted">Tell Foretrade what you did on the exchange. This closes nothing there.</p>
      <div className="grid grid-cols-2 gap-x-3 gap-y-4">
        <Field label="Closed at price" hint={p.mark ? `Now ${fmtPrice(p.mark)}` : undefined}>{(id) => <Amount id={id} value={price} set={setPrice} />}</Field>
        <Field label="Size closed" hint={`of ${p.qty}`}>{(id) => <Amount id={id} value={qty} set={setQty} />}</Field>
        <Field label="Fee (optional)">{(id) => <Amount id={id} value={fee} set={setFee} />}</Field>
        <Field label="When">{(id) => <Input id={id} type="datetime-local" className="h-12" value={at} onChange={(e) => setAt(e.target.value)} />}</Field>
      </div>
      {result != null && (
        <p className="mt-4 text-sm">
          Result <strong className="font-semibold tabular-nums">{fmtUsd(result, { sign: true })}</strong> after this fee, before funding.
        </p>
      )}
      <Problem text={error} />
      <Button type="submit" size="lg" className="mt-5 w-full" loading={busy}>
        Record it as closed
      </Button>
    </form>
  )
}

export function Field({ label, hint, wide, children }: { label: string; hint?: string; wide?: boolean; children: (id: string) => ReactNode }) {
  const id = useId()
  return (
    <div className={wide ? 'col-span-2' : 'min-w-0'}>
      <Label htmlFor={id}>{label}</Label>
      {children(id)}
      {hint && <p className="mt-1 text-xs text-muted tabular-nums">{hint}</p>}
    </div>
  )
}

export function Amount({ id, value, set, placeholder }: { id: string; value: string; set: (v: string) => void; placeholder?: string }) {
  return <Input id={id} className="h-12 tabular-nums" inputMode="decimal" autoComplete="off" maxLength={40} value={value} placeholder={placeholder} onChange={(e) => set(e.target.value)} />
}
