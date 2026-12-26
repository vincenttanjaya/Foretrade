import { useEffect, useRef, useState, type FormEvent } from 'react'
import { PageHeader } from '../../components/layout/AppShell'
import { Button } from '../../components/ui/Button'
import { Card } from '../../components/ui/Card'
import { EmptyState } from '../../components/ui/EmptyState'
import { Input } from '../../components/ui/Input'
import { IconAlert, IconPlus } from '../../components/ui/icons'
import { Skeleton } from '../../components/ui/Spinner'
import { Tabs } from '../../components/ui/Tabs'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtPct, fmtUsd } from '../../lib/format'
import { EXCHANGES, isRead, live, needsKey, SECRET_REFUSAL, secretLike, type LiveAccount, type LivePosition, type LiveSnapshot } from '../../lib/live'
import { usePoll } from '../../lib/usePoll'
import { watchedReal } from '../../lib/positionWatch'
import { usePositionWatch } from '../watch/usePositionWatch'
import { WatchChip } from '../watch/WatchChip'
import { AccountCard } from './AccountCard'
import { AddressForm } from './AddressForm'
import { Confirm, Dialog, Problem } from './Dialog'
import { ImportForm } from './ImportForm'
import { KeyForm } from './KeyForm'
import { PositionCard, RealBadge } from './PositionCard'
import { Amount, CloseForm, Field, PositionForm } from './PositionForm'
import { RecentFills } from './RecentFills'
import { byDanger, freshness, keyText, type Freshness, typed } from './words'

const POLL_MS = 15_000
const MAX_ACCOUNTS = 5

type Modal =
  | { kind: 'add' }
  | { kind: 'edit' | 'close' | 'delete'; p: LivePosition }
  | { kind: 'manage' | 'key' | 'remove'; account: LiveAccount }

/** "/live": what the user really holds, read from an exchange, entered by hand or imported. Read-only. */
export function LivePage() {
  const [data, setData] = useState<{ snap: LiveSnapshot; got: number } | null>(null)
  const [error, setError] = useState('')
  const [modal, setModal] = useState<Modal | null>(null)
  const [now, setNow] = useState(Date.now)
  const watch = usePositionWatch()
  const sent = useRef(0) // a slow read answered after a newer one is dropped

  async function load() {
    const n = ++sent.current
    try {
      const snap = await live.snapshot()
      if (n !== sent.current) return
      setData({ snap, got: Date.now() })
      setNow(Date.now())
      setError('')
    } catch (err) {
      if (n === sent.current) setError(errorMessage(err, "Couldn't load your trades."))
    }
  }
  usePoll(load, POLL_MS)
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 5_000)
    return () => clearInterval(timer)
  }, [])
  function done() {
    setModal(null)
    void load()
  }

  const accounts = data?.snap.accounts ?? []
  const positions = byDanger(accounts)
  // Ages are by the server's clock, plus the time since its answer.
  const age = (at?: string | null) => (at ? new Date(data!.snap.at).getTime() - new Date(at).getTime() + now - data!.got : 0)
  const fresh = new Map(accounts.map((a) => [a.id, freshness(a, age(a.syncedAt))]))
  const unprotected = positions.filter(({ p }) => p.stops === 'none').length
  const full = accounts.length >= MAX_ACCOUNTS

  return (
    <div className="mx-auto max-w-6xl px-4 pt-5 pb-8 md:px-8 md:py-10">
      <PageHeader
        label="Real money · read only"
        title="My trades"
        subtitle="What you really hold on an exchange, apart from your paper account. Foretrade can read it and can never trade it."
        actions={
          accounts.length ? (
            <Button variant="secondary" className="min-h-11" onClick={() => setModal({ kind: 'add' })}>
              <IconPlus size={16} /> Add
            </Button>
          ) : undefined
        }
      />
      {error && data && (
        <p role="status" className="mb-4 text-[13px] text-muted">
          Couldn't refresh. Trying again.
        </p>
      )}
      {!data && error ? (
        <EmptyState
          icon={<IconAlert size={20} />}
          title="Couldn't load your trades."
          description={error}
          action={
            <Button variant="secondary" className="min-h-11" onClick={load}>
              Try again
            </Button>
          }
        />
      ) : !data ? (
        <div className="space-y-4" aria-label="Loading" role="status">
          <Skeleton className="h-44 rounded-[14px]" />
          <Skeleton className="h-60 rounded-[14px]" />
        </div>
      ) : !accounts.length ? (
        <Start done={done} />
      ) : (
        <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_22rem]">
          <section aria-labelledby="live-positions" className="min-w-0 lg:order-1">
            <div className="mb-3 flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
              <h2 id="live-positions" className="font-display text-2xl font-medium">
                Open positions
              </h2>
              {positions.length > 0 && (
                <p className="text-[13px] text-muted">
                  {positions.length > 1 && 'Closest to liquidation first. '}
                  {unprotected > 0 && `${unprotected} of ${positions.length} ${unprotected === 1 ? 'has' : 'have'} no stop.`}
                </p>
              )}
            </div>
            <InShort accounts={accounts} fresh={fresh} />
            {positions.length ? (
              <div className="space-y-4">
                {positions.map(({ account, p }) => (
                  <PositionCard
                    key={p.id || `${p.accountId}:${p.venueSymbol}:${p.side}:${p.marginMode}`}
                    p={p}
                    account={account}
                    showAccount={accounts.length > 1}
                    stale={!!fresh.get(account.id)?.stale}
                    watch={watch.list && <WatchChip w={watchedReal(watch.list, p)} onChange={watch.replace} className="mt-4" />}
                    onEdit={() => setModal({ kind: 'edit', p })}
                    onClose={() => setModal({ kind: 'close', p })}
                    onDelete={() => setModal({ kind: 'delete', p })}
                  />
                ))}
              </div>
            ) : (
              <EmptyState
                title={accounts.some((a) => isRead(a.venue) && !a.syncedAt) ? 'Not read yet' : 'Nothing open'}
                description={accounts.some((a) => isRead(a.venue) && !a.syncedAt) ? 'Your positions appear here once the exchange has answered.' : 'Your next position appears here by itself if Foretrade reads the account from the exchange.'}
              />
            )}
            <RecentFills accounts={accounts} />
          </section>
          <section aria-labelledby="live-accounts" className="min-w-0 lg:order-2">
            <h2 id="live-accounts" className="mb-3 font-display text-2xl font-medium">
              {accounts.length > 1 ? 'Accounts' : 'Account'}
            </h2>
            <div className="space-y-4">
              {accounts.map((a) => (
                <AccountCard
                  key={a.id}
                  a={a}
                  fresh={fresh.get(a.id) ?? null}
                  keyNote={keyText(a, age(a.key?.checkedAt))}
                  onManage={() => setModal({ kind: 'manage', account: a })}
                  onKey={() => setModal({ kind: 'key', account: a })}
                  onRemove={() => setModal({ kind: 'remove', account: a })}
                />
              ))}
            </div>
          </section>
        </div>
      )}

      {modal?.kind === 'add' && (
        <Dialog title="Add real trades" onClose={() => setModal(null)}>
          <Ways accounts={accounts} full={full} done={done} />
        </Dialog>
      )}
      {modal?.kind === 'edit' && (
        <Dialog title={`Edit ${modal.p.symbol}`} onClose={() => setModal(null)}>
          <PositionForm accounts={accounts} position={modal.p} onDone={done} />
        </Dialog>
      )}
      {modal?.kind === 'close' && (
        <Dialog title={`Closed ${modal.p.symbol}?`} onClose={() => setModal(null)}>
          <CloseForm position={modal.p} onDone={done} />
        </Dialog>
      )}
      {modal?.kind === 'delete' && (
        <Confirm
          title={`Delete ${modal.p.symbol}?`}
          body="This removes the position and its trades from Foretrade, as if you had never entered it. Your exchange is not touched. If you closed it, choose “I closed it” instead, so the result is kept."
          action="Delete"
          run={() => live.forget(modal.p.id).then(load)}
          onClose={() => setModal(null)}
        />
      )}
      {modal?.kind === 'manage' && (
        <Dialog title={modal.account.label} onClose={() => setModal(null)}>
          <AccountForm a={modal.account} onDone={done} />
        </Dialog>
      )}
      {modal?.kind === 'key' && needsKey(modal.account.venue) && (
        <Dialog title={`A new key for ${modal.account.label}`} onClose={() => setModal(null)}>
          <KeyForm venue={modal.account.venue} account={modal.account} onDone={done} />
        </Dialog>
      )}
      {modal?.kind === 'remove' && (
        <Confirm
          title={`Remove ${modal.account.label}?`}
          body={`Foretrade deletes everything it stored for this account: its positions, trades and funding${needsKey(modal.account.venue) ? ', and the key' : ''}. Your account on the exchange is not touched. This can't be undone.`}
          action="Remove account"
          run={() => live.remove(modal.account.id).then(load)}
          onClose={() => setModal(null)}
        />
      )}
    </div>
  )
}

/** On a phone the account cards are far below, so the numbers that decide, and their age, are told here too. */
function InShort({ accounts, fresh }: { accounts: LiveAccount[]; fresh: Map<string, Freshness | null> }) {
  return (
    <ul className="mb-4 space-y-2 lg:hidden">
      {accounts.map((a) => {
        const f = fresh.get(a.id)
        const facts = [
          a.equity != null && `equity ${fmtUsd(a.equity)}`,
          a.effectiveLeverage != null && `${a.effectiveLeverage.toFixed(1)}× real leverage`,
          a.marginRatioPct != null && `${fmtPct(a.marginRatioPct, { decimals: 0 })} of margin used up`,
        ].filter((x) => x)
        if (!f && !facts.length) return null
        return (
          <li key={a.id} className={cx('rounded-lg px-3 py-2.5 text-[13px] leading-relaxed', f?.stale ? 'bg-down/8' : 'bg-surface-2')}>
            <span className="font-medium">{a.label}</span>
            {facts.length > 0 && <span className="tabular-nums">: {facts.join(', ')}</span>}
            {f && <span className={cx('block', f.stale ? 'font-medium text-down' : 'text-muted')}>{f.text}</span>}
          </li>
        )
      })}
    </ul>
  )
}

/** The first visit. */
function Start({ done }: { done: () => void }) {
  return (
    <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
      <Card className="p-5 sm:p-6">
        <h2 className="font-display text-2xl font-medium">Bring in what you hold</h2>
        <div className="mt-4">
          <Ways accounts={[]} full={false} done={done} />
        </div>
      </Card>
      <div className="px-1 text-sm leading-relaxed">
        <h2 className="font-display text-xl font-medium">What you get</h2>
        <ul className="mt-3 list-disc space-y-2 pl-5 marker:text-muted">
          <li>How far the price is from liquidating each position, the closest first.</li>
          <li>Which positions have no stop, and what a stop would cost you from here.</li>
          <li>Your real leverage: everything you hold against your equity, not the setting.</li>
          <li>What funding costs you a day.</li>
        </ul>
        <h2 className="mt-6 font-display text-xl font-medium">What Foretrade can't do</h2>
        <p className="mt-2 text-muted">
          Place, change or close an order, or move money. For Binance and Bitget it takes only a key that can read, and refuses any other. Everything on this page carries <RealBadge />, so you never mistake it for your paper account.
        </p>
      </div>
    </div>
  )
}

/** The three ways to add real trades. */
function Ways({ accounts, full, done }: { accounts: LiveAccount[]; full: boolean; done: () => void }) {
  const [way, setWay] = useState<'exchange' | 'hand' | 'file'>('exchange')
  const [venue, setVenue] = useState<keyof typeof EXCHANGES>('popdex')
  const blocked = full && (way === 'exchange' || !accounts.some((a) => a.venue === (way === 'hand' ? 'manual' : 'import')))
  return (
    <>
      <Tabs
        aria-label="How to add them"
        value={way}
        onChange={setWay}
        items={[{ value: 'exchange', label: 'Exchange' }, { value: 'hand', label: 'By hand' }, { value: 'file', label: 'From a file' }]}
        className="mb-5 w-full [&>button]:h-11 [&>button]:flex-1 [&>button]:px-1"
      />
      {blocked ? (
        <p className="text-sm leading-relaxed">You have {MAX_ACCOUNTS} accounts here, the most Foretrade keeps. Remove one first.</p>
      ) : way === 'exchange' ? (
        <>
          <Tabs
            aria-label="Which exchange"
            value={venue}
            onChange={setVenue}
            items={[{ value: 'popdex', label: 'PopDEX' }, { value: 'binance', label: 'Binance' }, { value: 'bitget', label: 'Bitget' }]}
            className="mb-5 w-full [&>button]:h-11 [&>button]:flex-1 [&>button]:px-1"
          />
          {venue === 'popdex' ? <AddressForm onDone={done} /> : <KeyForm key={venue} venue={venue} onDone={done} />}
        </>
      ) : way === 'hand' ? (
        <PositionForm accounts={accounts} onDone={done} />
      ) : (
        <ImportForm accounts={accounts} onDone={done} />
      )}
    </>
  )
}

/** Name and, for an account Foretrade can't read, its balance. */
function AccountForm({ a, onDone }: { a: LiveAccount; onDone: () => void }) {
  const [label, setLabel] = useState(a.label)
  const [balance, setBalance] = useState(a.balance == null ? '' : a.balance.toFixed(2))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const start = useRef(balance)
  async function submit(e: FormEvent) {
    e.preventDefault()
    const amount = typed(balance)
    if (balance.trim() && amount == null) return setError('The balance must be a number.')
    setBusy(true)
    setError('')
    try {
      await live.update(a.id, balance === start.current ? { label } : { label, balance: amount })
      onDone()
    } catch (err) {
      setError(errorMessage(err))
      setBusy(false)
    }
  }
  return (
    <form onSubmit={submit} noValidate className="space-y-4">
      <Field label="Name">
        {(id) => (
          <Input
            id={id} className="h-12" value={label} maxLength={300} autoComplete="off"
            onChange={(e) => {
              const secret = secretLike(e.target.value)
              setLabel(secret ? '' : e.target.value)
              setError(secret ? SECRET_REFUSAL : '')
            }}
          />
        )}
      </Field>
      {!isRead(a.venue) && (
        <>
          <Field label="Balance now, without open profit (optional)">{(id) => <Amount id={id} value={balance} set={setBalance} />}</Field>
          <p className="text-[13px] leading-relaxed text-muted">
            With the wallet balance your exchange shows, Foretrade can estimate your equity, real leverage and a liquidation that counts all positions together. What you close from now on is added to it.
          </p>
        </>
      )}
      <Problem text={error} />
      <Button type="submit" size="lg" className="w-full" loading={busy}>
        Save
      </Button>
    </form>
  )
}
