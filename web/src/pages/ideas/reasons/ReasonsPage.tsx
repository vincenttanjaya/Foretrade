import { useEffect, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { PageHeader } from '../../../components/layout/AppShell'
import { AssetIcon } from '../../../components/ui/AssetIcon'
import { Badge } from '../../../components/ui/Badge'
import { Button } from '../../../components/ui/Button'
import { EmptyState } from '../../../components/ui/EmptyState'
import { LoadMore } from '../../../components/ui/LoadMore'
import { Skeleton } from '../../../components/ui/Spinner'
import { Tabs } from '../../../components/ui/Tabs'
import { errorMessage } from '../../../lib/errors'
import { OUTCOME_LABEL, reasonsApi, type Reason, type ReasonPage as Page } from '../../../lib/reasons'
import { fmtDay } from '../../../lib/value'
import { IdeasTabs } from '../IdeasTabs'
import { Origin, State } from './parts'
import { SaveReason } from './SaveReason'

type Show = 'open' | 'closed'

/** "/ideas/reasons": every reason the user keeps, the ones that need them first; and the record of the closed ones. */
export function ReasonsPage() {
  const [params, setParams] = useSearchParams()
  const show: Show = params.get('show') === 'closed' ? 'closed' : 'open'
  const [got, setGot] = useState<{ show: Show; data: Page } | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [more, setMore] = useState({ busy: false, error: '' })
  const shown = useRef(show)
  shown.current = show

  useEffect(() => {
    const ctrl = new AbortController()
    setError('')
    reasonsApi.list({ show }, ctrl.signal).then(
      (data) => setGot({ show, data }),
      (err) => {
        if (!ctrl.signal.aborted) setError(errorMessage(err, "Couldn't load your reasons."))
      },
    )
    return () => ctrl.abort()
  }, [show, attempt])

  async function loadMore() {
    if (!got) return
    setMore({ busy: true, error: '' })
    try {
      const next = await reasonsApi.list({ show, offset: got.data.reasons.length })
      if (shown.current === show) setGot((g) => g && { show, data: { ...next, reasons: [...g.data.reasons, ...next.reasons.filter((n) => !g.data.reasons.some((r) => r.id === n.id))] } })
      setMore({ busy: false, error: '' })
    } catch (err) {
      setMore({ busy: false, error: errorMessage(err, "Couldn't load more.") })
    }
  }

  const data = got?.show === show ? got.data : null
  const counts = got?.data
  const save = <SaveReason origin="free" label="Save a reason" variant="primary" className="min-h-11" onSaved={() => setAttempt((n) => n + 1)} />
  return (
    <div className="mx-auto max-w-4xl px-4 py-8 md:px-8 md:py-10">
      <PageHeader title="My reasons" subtitle="Why you hold or want something, kept with the figures of that day. Checked daily: is it still true?" actions={save} />
      <IdeasTabs />
      {counts && counts.open + counts.closed > 0 && (
        <div className="mb-4">
          <Tabs aria-label="Show" value={show} onChange={(v) => setParams(v === 'closed' ? { show: v } : {}, { replace: true })}
            items={[{ value: 'open', label: `Open ${counts.open}` }, { value: 'closed', label: `Closed ${counts.closed}` }]} />
        </div>
      )}
      <div aria-live="polite" aria-busy={!data && !error}>
        {error ? (
          <EmptyState title="Your reasons didn't load." description={error} action={<Button variant="secondary" className="min-h-11" onClick={() => setAttempt((n) => n + 1)}>Try again</Button>} />
        ) : !data ? (
          <ul className="space-y-3">{[0, 1, 2].map((i) => <li key={i}><Skeleton className="h-36 w-full rounded-[14px]" /></li>)}</ul>
        ) : data.reasons.length === 0 ? (
          show === 'closed' ? (
            <EmptyState title="Nothing closed yet." description="When you close a reason you say what happened and whether you were right. That record collects here." />
          ) : (
            <EmptyState title={data.closed ? 'No open reasons.' : 'Write down why, while you still know.'}
              description="Save your reason from an idea, from a position, or here. Foretrade keeps the figures of that day and tells you when something you named as proof against you happens." />
          )
        ) : (
          <>
            {show === 'closed' && <Record page={data} />}
            <ul className="space-y-3">{data.reasons.map((r) => <li key={r.id}><Row reason={r} /></li>)}</ul>
            <LoadMore older={{ more: data.more, ...more, load: loadMore }} note={`${data.reasons.length} loaded`} />
          </>
        )}
      </div>
    </div>
  )
}

/** How often the user was right, in counts: a share of a handful would say more than is known. */
function Record({ page: { record: r, closed } }: { page: Page }) {
  return (
    <p className="mb-4 text-[14px] leading-relaxed text-text">
      Of {closed} closed: right {r.right}, partly right {r.partly}, wrong {r.wrong}, can&apos;t say {r.unclear}.
      {closed < 20 && <span className="text-muted"> Too few to say how good your reasons are.</span>}
    </p>
  )
}

function Row({ reason: r }: { reason: Reason }) {
  const price = r.check.facts[0]
  return (
    <article aria-label={`${r.name}: ${r.words.slice(0, 60)}`} className="card relative p-4 transition-colors hover:border-muted/50 sm:p-5">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        {r.closedAt ? <Badge tone={r.outcome === 'right' ? 'up' : r.outcome === 'wrong' ? 'down' : 'neutral'}>{r.outcome && OUTCOME_LABEL[r.outcome]}</Badge> : <State state={r.check.state} />}
        {r.due && <Badge tone="accent">Time to look</Badge>}
        <span className="flex min-w-0 items-center gap-2">
          <AssetIcon symbol={r.symbol} name={r.name} size={24} />
          {/* The whole card is the link. */}
          <Link to={`/ideas/reasons/${r.id}`} className="truncate text-[15.5px] font-semibold text-text before:absolute before:inset-0 before:content-['']">{r.name}</Link>
          <span className="font-mono text-[12px] text-muted">{r.symbol !== r.name && r.symbol}</span>
        </span>
        <Origin reason={r} />
      </div>
      <p className="mt-3 text-[14px] leading-relaxed text-text">{r.closedAt ? r.happened || 'You did not write what happened.' : r.check.headline}</p>
      {!r.closedAt && r.check.state === 'weakening' && <p className="mt-1 text-[13px] leading-relaxed text-muted">{r.check.why[0]}</p>}
      {!r.closedAt && r.check.onlyPrice && <p className="mt-1 text-[13px] leading-relaxed text-muted">{r.check.why.at(-1)}</p>}
      <p className="mt-2 line-clamp-2 text-[13.5px] leading-relaxed text-muted [overflow-wrap:anywhere]">“{r.words}”</p>
      <p className="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-[12.5px] text-muted">
        <span>Saved {fmtDay(r.savedAt)}</span>
        {price && (
          <span className="tabular-nums">
            {price.then.text || 'No price then'} → {price.now.text || 'no price now'}
            {price.changeText && ` (${price.changeText})`}
          </span>
        )}
        <span>{r.closedAt ? `Closed ${fmtDay(r.closedAt)}` : `Look again ${fmtDay(r.reviewOn)}`}</span>
      </p>
    </article>
  )
}
