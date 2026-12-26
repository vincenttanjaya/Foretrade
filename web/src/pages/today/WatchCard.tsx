// The last card of Today: the markets the user follows, in their own order.
import { useRef, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { useToast } from '../../components/toast'
import { AssetIcon } from '../../components/ui/AssetIcon'
import { Button } from '../../components/ui/Button'
import { Card } from '../../components/ui/Card'
import { IconArrowDown, IconArrowUp, IconEdit } from '../../components/ui/icons'
import { Input } from '../../components/ui/Input'
import { PriceChange } from '../../components/ui/PriceChange'
import { Sparkline } from '../../components/ui/Sparkline'
import { Tabs } from '../../components/ui/Tabs'
import { errorMessage } from '../../lib/errors'
import { usePoll } from '../../lib/usePoll'
import { away, fromHigh, moved, useWatch, watch, type Watchlist, type WatchItem, type WatchRow } from '../../lib/watch'
import { fmtIn } from '../automations/pipeline'

/** Not there until something is watched: the star on a market's page is where it begins. */
export function WatchCard() {
  const w = useWatch()
  const [chosen, setChosen] = useState('')
  const [editing, setEditing] = useState(false)
  const lists = w?.lists ?? []
  const list = lists.find((l) => l.id === chosen) ?? lists[0]
  if (!list || (lists.length === 1 && list.items.length === 0 && !editing)) return null
  return (
    <Card>
      <section aria-labelledby="today-watching">
        <div className="flex min-h-12 items-center justify-between gap-3 px-4 pt-2 md:px-5">
          <h2 id="today-watching" className="font-display text-[19px] font-medium">
            Watching
          </h2>
          <button type="button" aria-pressed={editing} onClick={() => setEditing(!editing)} className="-mr-2 min-h-11 px-2 text-[13px] font-medium text-accent-ink hover:underline">
            {editing ? 'Done' : 'Arrange'}
          </button>
        </div>
        {lists.length > 1 && (
          <div className="overflow-x-auto px-4 pb-3 md:px-5">
            <Tabs aria-label="Watchlist" size="sm" value={list.id} onChange={setChosen} items={lists.map((l) => ({ value: l.id, label: l.name }))} />
          </div>
        )}
        {editing ? <Arrange key={list.id} list={list} onChoose={setChosen} /> : <Rows key={list.id} list={list} />}
      </section>
    </Card>
  )
}

function Rows({ list }: { list: Watchlist }) {
  const [read, setRead] = useState<{ rows: Map<string, WatchRow>; more: boolean } | null>(null)
  const [error, setError] = useState('')
  const sent = useRef(0)
  usePoll(
    async () => {
      const n = ++sent.current
      try {
        const next = await watch.rows(list.id)
        if (n !== sent.current) return
        setRead({ rows: new Map(next.rows.map((r) => [r.symbol, r])), more: next.more })
        setError('')
      } catch (err) {
        if (n === sent.current) setError(errorMessage(err, 'Something went wrong.'))
      }
    },
    read?.more ? 5_000 : 60_000, // a long list's history is read in parts
    true,
    list.items.map((i) => i.symbol).sort().join(' '),
  )
  if (!list.items.length) return <p className="px-4 pb-4 text-[13px] leading-relaxed text-muted md:px-5">Nothing on this list yet. Tap the star on a market's page, then choose this list.</p>
  return (
    <>
      {error && (
        <p role="status" className="px-4 pb-3 text-[13px] text-muted md:px-5">
          {read ? "Couldn't refresh the prices. These are the last ones read." : "The prices didn't load. Trying again by itself."}
        </p>
      )}
      <ul className="divide-y divide-border border-t border-border">
        {list.items.map((i) => (
          <Row key={i.symbol} item={i} row={read?.rows.get(i.symbol)} waiting={!read && !error} />
        ))}
      </ul>
    </>
  )
}

function Row({ item: i, row: r, waiting }: { item: WatchItem; row?: WatchRow; waiting: boolean }) {
  const price = r?.price ?? null
  const target = i.target != null && price != null && r!.currency === i.currency ? (i.target / price - 1) * 100 : null
  const facts = [
    r?.change7dPct != null && `7 days ${r.change7dPct < 0 ? '−' : '+'}${away(r.change7dPct)}`,
    r?.fromHighPct != null && fromHigh(r.fromHighPct, r.highSince),
  ].filter(Boolean)
  return (
    <li className="relative flex gap-3 px-4 py-3 transition-colors hover:bg-surface-2/60 md:px-5">
      <AssetIcon symbol={i.symbol} name={i.name} size={32} className="mt-0.5 shrink-0" />
      <div className="min-w-0 flex-1">
        <div className="flex items-start gap-3">
          <div className="min-w-0 flex-1">
            {r && !r.known ? (
              <span className="font-mono text-[14px] font-medium">{i.symbol}</span>
            ) : (
              <Link
                to={`/trade/${i.symbol}`}
                className="font-mono text-[14px] font-medium after:absolute after:inset-0 focus-visible:outline-none focus-visible:after:rounded-lg focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-accent-ink"
              >
                {i.symbol}
              </Link>
            )}
            <span className="block truncate text-[12.5px] text-muted">{r && !r.known ? 'Foretrade no longer has this market.' : i.name}</span>
          </div>
          {r && r.spark.length > 1 && <Sparkline values={r.spark} width={64} height={26} className="mt-1 shrink-0" />}
          <div className="shrink-0 text-right">
            <span className="block font-mono text-[14px] tabular-nums">{price != null ? fmtIn(price, r!.currency) : waiting ? <span className="text-muted">…</span> : <span className="text-[12.5px] text-muted">No price</span>}</span>
            {r?.change24hPct != null && <PriceChange value={r.change24hPct} className="text-[12px]" />}
            {r?.freshness && <span className="block text-[11.5px] text-muted">{r.freshness === 'old' ? 'last known price' : 'delayed'}</span>}
          </div>
        </div>
        {facts.length > 0 && <p className="mt-1 text-[12.5px] leading-snug text-muted">{facts.join(' · ')}</p>}
        {i.target != null && (
          <p className="mt-0.5 text-[12.5px] leading-snug">
            Target {fmtIn(i.target, i.currency)}
            {target != null && <span className="text-muted">{Math.abs(target) < 0.05 ? ', where the price is now' : `, ${away(target)} ${target < 0 ? 'below' : 'above'} the price`}</span>}
          </p>
        )}
        {i.note && <p className="mt-0.5 text-[12.5px] leading-snug text-muted italic [overflow-wrap:anywhere]">{i.note}</p>}
      </div>
    </li>
  )
}

/** Order, notes and the lists themselves. */
function Arrange({ list, onChoose }: { list: Watchlist; onChoose: (id: string) => void }) {
  const w = useWatch()!
  const { toast } = useToast()
  const [busy, setBusy] = useState(false)
  const [form, setForm] = useState<'rename' | 'new' | 'delete' | null>(null)
  const [name, setName] = useState('')

  async function run(change: () => Promise<void>) {
    if (busy) return
    setBusy(true)
    try {
      await change()
      setForm(null)
    } catch (err) {
      toast(errorMessage(err, 'Could not save this. Please try again.'), 'error')
      void w.reload() // it may have changed elsewhere
    } finally {
      setBusy(false)
    }
  }
  const symbols = list.items.map((i) => i.symbol)
  const move = (symbol: string, by: -1 | 1) => run(async () => w.took(await watch.edit(list.id, { order: moved(symbols, symbol, by) })))
  const open = (kind: 'rename' | 'new') => {
    setName(kind === 'rename' ? list.name : '')
    setForm(kind)
  }
  const save = (e: FormEvent) => {
    e.preventDefault()
    void run(async () => {
      const saved = form === 'rename' ? await watch.edit(list.id, { name }) : await watch.create(name)
      w.took(saved)
      onChoose(saved.id)
    })
  }
  const round = 'grid size-11 place-items-center rounded-full text-muted hover:bg-surface-2 hover:text-text disabled:opacity-30'
  return (
    <>
      <ul className="divide-y divide-border border-t border-border">
        {list.items.map((i, n) => (
          <li key={i.symbol} className="flex items-center gap-1 px-4 py-1.5 md:px-5">
            <span className="min-w-0 flex-1">
              <span className="block font-mono text-[14px] font-medium">{i.symbol}</span>
              <span className="block truncate text-[12.5px] text-muted">{i.name}</span>
            </span>
            <button type="button" className={round} aria-label={`Move ${i.symbol} up`} disabled={busy || n === 0} onClick={() => move(i.symbol, -1)}>
              <IconArrowUp size={17} />
            </button>
            <button type="button" className={round} aria-label={`Move ${i.symbol} down`} disabled={busy || n === list.items.length - 1} onClick={() => move(i.symbol, 1)}>
              <IconArrowDown size={17} />
            </button>
            <button type="button" className={round} aria-label={`Change or stop watching ${i.symbol}`} aria-haspopup="dialog" onClick={() => w.edit(i.symbol)}>
              <IconEdit size={17} />
            </button>
          </li>
        ))}
      </ul>
      <div className="border-t border-border px-4 py-3 md:px-5">
        {form === 'delete' ? (
          <div className="flex flex-wrap items-center gap-2 text-[13.5px]">
            <span className="mr-auto">
              Delete “{list.name}”{list.items.length > 0 && ` and its ${list.items.length === 1 ? 'market' : `${list.items.length} markets`}`}?
            </span>
            <Button variant="secondary" className="min-h-11" onClick={() => setForm(null)}>
              Keep it
            </Button>
            <Button
              variant="danger"
              className="min-h-11"
              loading={busy}
              onClick={() =>
                run(async () => {
                  await watch.drop(list.id)
                  w.gone(list.id)
                })
              }
            >
              Delete
            </Button>
          </div>
        ) : form ? (
          <form onSubmit={save} className="flex flex-wrap items-center gap-2">
            <Input aria-label={form === 'rename' ? 'New name of the list' : 'Name of the new list'} autoFocus maxLength={40} required value={name} onChange={(e) => setName(e.target.value)} className="min-w-0 flex-1 basis-40" />
            <Button variant="secondary" className="min-h-11" onClick={() => setForm(null)}>
              Cancel
            </Button>
            <Button type="submit" className="min-h-11" loading={busy} disabled={!name.trim()}>
              Save
            </Button>
          </form>
        ) : (
          <div className="flex flex-wrap gap-2">
            <Button variant="secondary" className="min-h-11" onClick={() => open('new')}>
              New list
            </Button>
            <Button variant="secondary" className="min-h-11" onClick={() => open('rename')}>
              Rename
            </Button>
            <Button variant="ghost" className="min-h-11 text-down" onClick={() => setForm('delete')}>
              Delete list
            </Button>
          </div>
        )}
      </div>
    </>
  )
}
