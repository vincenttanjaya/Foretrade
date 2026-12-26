import { useEffect, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { Card } from '../../components/ui/Card'
import { Skeleton } from '../../components/ui/Spinner'
import { errorMessage } from '../../lib/errors'
import { changedWhen, exchangeChanges, type ExchangeChange, type ExchangeTerms } from '../../lib/exchanges'

const FEW = 6

/** "What changed on the exchanges": leverage caps, margin steps, new and dropped contracts, and how current that knowledge is. */
export function ExchangeChanges() {
  const [data, setData] = useState<{ exchanges: ExchangeTerms[]; changes: ExchangeChange[] } | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [all, setAll] = useState(false)
  const section = useRef<HTMLElement>(null)
  const asked = useLocation().hash === '#exchanges' // from a notice or Today
  useEffect(() => {
    const ctrl = new AbortController()
    setError('')
    exchangeChanges(ctrl.signal).then(setData, (err) => {
      if (!ctrl.signal.aborted) setError(errorMessage(err, "Couldn't load what changed."))
    })
    return () => ctrl.abort()
  }, [attempt])
  useEffect(() => {
    if (asked) section.current?.scrollIntoView?.({ block: 'start' })
  }, [asked, data])

  const changes = data?.changes ?? []
  const shown = all ? changes : changes.slice(0, FEW)
  return (
    <section ref={section} id="exchanges" aria-labelledby="exchanges-title" className="mt-8 scroll-mt-4">
      <h2 id="exchanges-title" className="font-display text-[19px] leading-snug font-medium text-text">What changed on the exchanges</h2>
      <p className="mt-1 mb-3 text-[13px] leading-relaxed text-muted">Leverage caps, margin steps, and contracts that are new, halted or gone. A lower cap or a higher margin can liquidate a position that looked safe.</p>
      {error ? (
        <Card className="flex flex-wrap items-center justify-between gap-3 p-4">
          <p role="alert" className="text-[13.5px] text-down">{error}</p>
          <Button variant="secondary" className="h-11" onClick={() => setAttempt(attempt + 1)}>Retry</Button>
        </Card>
      ) : !data ? (
        <div role="status" aria-label="Loading what changed on the exchanges"><Skeleton className="h-24 w-full" /></div>
      ) : (
        <Card className="overflow-hidden">
          <ul aria-label="How current the terms are" className="space-y-1.5 border-b border-border bg-surface-2/50 px-4 py-3 text-[12.5px] leading-relaxed text-muted">
            {data.exchanges.map((x) => (
              <li key={x.venue}><span className="font-medium text-text">{x.venue}.</span> <span className={x.old && x.watch ? 'text-accent-ink' : undefined}>{x.says}</span></li>
            ))}
          </ul>
          {changes.length === 0 ? (
            <p className="px-4 py-4 text-[13.5px] text-muted">No change seen yet. One appears here once it was read twice.</p>
          ) : (
            <ul aria-label="Changes" className="divide-y divide-border">{shown.map((c) => <Change key={c.id} change={c} />)}</ul>
          )}
          {changes.length > shown.length && (
            <button type="button" onClick={() => setAll(true)} className="min-h-11 w-full border-t border-border px-4 text-left text-[13.5px] font-medium text-accent-ink hover:bg-surface-2/60">Show all {changes.length}</button>
          )}
        </Card>
      )}
    </section>
  )
}

function Change({ change: c }: { change: ExchangeChange }) {
  const name = c.symbol || c.contract
  return (
    <li className={c.mine ? 'border-l-2 border-l-accent px-4 py-3' : 'border-l-2 border-l-transparent px-4 py-3'}>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        {c.symbol ? <Link to={`/trade/${encodeURIComponent(c.symbol)}`} className="tap font-mono text-[14px] font-medium text-text hover:underline">{name}</Link> : <span className="font-mono text-[14px] font-medium text-text">{name}</span>}
        <span className="text-[12.5px] text-muted">{c.venue}</span>
        {c.direction && <Badge tone={c.direction === 'tighter' ? 'down' : 'outline'}>{c.direction === 'tighter' ? 'Stricter' : 'Looser'}</Badge>}
        {c.mine && <Badge tone="accent">Yours</Badge>}
      </div>
      <ul className="mt-1 space-y-0.5 text-[13.5px] leading-snug text-text">{c.says.map((s) => <li key={s}>{s}</li>)}</ul>
      <p className="mt-1 text-[12px] text-muted">{changedWhen(c)}</p>
    </li>
  )
}
