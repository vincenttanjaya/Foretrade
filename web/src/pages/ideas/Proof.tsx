// "Has this worked?": every pick since the record began and the same rules on past dates, against each pick's home index
// and against the rest of the list. The server decides what may be claimed; nothing here is singled out as an example.
import { useEffect, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { Skeleton } from '../../components/ui/Spinner'
import { Tabs } from '../../components/ui/Tabs'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtPct } from '../../lib/format'
import { fmtDay, fmtLocal, valueApi, type IdeaPick, type IdeaProof, type PickLine, type PickScore, type ProofStatus, type VerdictTally } from '../../lib/value'
import { Fold } from './parts'

type Tab = 'forward' | 'past'
const signed = (n: number | null) => fmtPct(n, { sign: true, decimals: 1 })
const points = (n: number) => n.toLocaleString('en-US', { minimumFractionDigits: 1, maximumFractionDigits: 1, signDisplay: 'exceptZero' })
const many = (n: number, one: string, more = `${one}s`) => `${n.toLocaleString('en-US')} ${n === 1 ? one : more}`

export function Proof() {
  const [proof, setProof] = useState<IdeaProof | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [tab, setTab] = useState<Tab>('forward')
  useEffect(() => {
    const ctrl = new AbortController()
    setError('')
    valueApi.record(ctrl.signal).then(setProof, (err) => {
      if (!ctrl.signal.aborted) setError(errorMessage(err, "Couldn't load the record."))
    })
    return () => ctrl.abort()
  }, [attempt])

  return (
    <section className="card p-5" aria-labelledby="proof" aria-busy={!proof && !error}>
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3">
        <h2 id="proof" className="font-display text-[22px] font-medium text-text">Has this worked?</h2>
        {proof && (
          <Tabs<Tab> aria-label="Which picks" size="sm" value={tab} onChange={setTab}
            items={[{ value: 'forward', label: 'Real picks' }, { value: 'past', label: 'Test on the past' }]} />
        )}
      </div>
      {error ? (
        <div className="mt-3 flex flex-wrap items-center gap-3 text-[13.5px] text-muted">
          <p>{error}</p>
          <Button variant="secondary" className="min-h-11" onClick={() => setAttempt((n) => n + 1)}>Try again</Button>
        </div>
      ) : !proof ? (
        <Skeleton className="mt-4 h-28 w-full rounded-xl" />
      ) : (
        <>
          {tab === 'forward' ? <Forward proof={proof} /> : <Past proof={proof} />}
          <Fold title="When this page claims anything">
            <div className="space-y-2.5 pb-2 text-[13px] leading-relaxed text-muted">
              <p>{proof.rule}</p>
              <p>
                Results count from the first close after the page showed a pick, in the stock's own currency. Against an index, prices
                are compared without dividends, because the index's are not known here. Against the rest of the list, dividends are
                counted on both sides. A few big winners carry an index, so most stocks trail one: the rest of the list is the fairer
                test. A stock counts as a new pick once a year at most.
              </p>
            </div>
          </Fold>
          <Verdicts verdicts={proof.verdicts} />
        </>
      )}
    </section>
  )
}

const Lead = ({ children }: { children: ReactNode }) => <p className="mt-3 max-w-3xl text-[16px] leading-snug font-medium text-text">{children}</p>
const Quiet = ({ children }: { children: ReactNode }) => <p className="mt-1.5 max-w-3xl text-[13.5px] leading-relaxed text-muted">{children}</p>

function Forward({ proof: { forward: f } }: { proof: IdeaProof }) {
  return (
    <>
      <Lead>{f.text}</Lead>
      <Quiet>
        {f.count === 0
          ? 'The record starts with the first stock that passes all three questions. Each one is then kept as the page showed it, and cannot be changed or taken out.'
          : `${many(f.count, 'pick')} since ${fmtDay(f.since)}, each kept as the page showed it that day. None can be changed or taken out, and one that is delisted still counts, at its last price.`}
      </Quiet>
      <Lines lines={f.lines} />
      {f.picks.length > 0 && (
        <Fold title={f.count > f.picks.length ? `The newest ${f.picks.length} of ${f.count} picks` : `Every pick since ${fmtDay(f.since)}`}>
          <Picks picks={f.picks} />
        </Fold>
      )}
    </>
  )
}

const LEANS = { flatters: 'Flatters the rules', harms: 'Works against them', either: 'Could go either way' } as const

function Past({ proof: { past: p } }: { proof: IdeaProof }) {
  if (p.state !== 'done')
    return (
      <>
        <Lead>No result yet.</Lead>
        <Quiet>
          {p.state === 'off'
            ? 'The daily read is switched off on this server, so the test cannot run.'
            : p.state === 'waiting'
              ? 'The test runs by itself after every company has been read.'
              : `The test is running: ${p.read} of ${p.of} companies read. It goes slowly, to be polite to the data source.`}{' '}
          It asks what today's rules would have picked at the end of each month of the past five years, using only what was public then.
        </Quiet>
      </>
    )
  return (
    <>
      <Lead>{p.text}</Lead>
      <Quiet>
        {p.judged === 0
          ? 'No company had enough figures on any past date.'
          : `Today's rules, run as if on ${many(p.dates, 'month end')} from ${fmtDay(p.from)} to ${fmtDay(p.to)}, using only what was public then: ${many(p.companies, 'company', 'companies')}, ${many(p.picks, 'pick')}.`}
        {p.unread > 0 && ` ${many(p.unread, 'company', 'companies')} could not be read this time.`} Finished {fmtDay(p.finishedAt)}.
      </Quiet>
      <Lines lines={p.lines} />
      <h3 className="mt-5 text-[14px] font-semibold text-text">Why this is weaker proof than real picks</h3>
      <ul className="mt-1 divide-y divide-border border-y border-border">
        {p.biases.map((b) => (
          <li key={b.text} className="py-2.5 text-[13.5px] leading-relaxed text-muted sm:flex sm:justify-between sm:gap-6">
            <span className="max-w-3xl">{b.text}</span>
            <span className={cx('mt-0.5 block shrink-0 text-[12.5px] font-medium sm:mt-0', b.leans === 'flatters' ? 'text-down' : 'text-text')}>{LEANS[b.leans]}</span>
          </li>
        ))}
      </ul>
    </>
  )
}

/** Every horizon with a result, none singled out; the ones without are named. */
function Lines({ lines }: { lines: PickLine[] }) {
  const have = lines.filter((l) => l.n > 0)
  const none = lines.filter((l) => l.n === 0).map((l) => l.months)
  // One scale for every bar, so that lengths can be compared.
  const reach = Math.max(1, ...have.flatMap((l) => [l.index, l.list]).flatMap((s) => [...(s.medianRange ?? []), s.medianPct ?? 0]).map(Math.abs))
  return (
    <>
      {have.length > 0 && (
        <ul className="mt-4 grid gap-3 md:grid-cols-2">
          {have.map((l) => (
            <li key={l.months} aria-label={`After ${many(l.months, 'month')}`} className="rounded-xl border border-border p-4">
              <p className="flex flex-wrap items-baseline justify-between gap-x-3">
                <span className="text-[15px] font-semibold text-text">After {many(l.months, 'month')}</span>
                <span className="text-[13px] text-muted">{many(l.n, 'result')}</span>
              </p>
              <Versus label="Against the rest of the list" score={l.list} reach={reach} missing="Who else was on the list was not kept for these." />
              <Versus label="Against their home indexes" score={l.index} reach={reach} missing="We have no index for these markets." />
              <p className="mt-3 border-t border-border pt-2.5 text-[12.5px] leading-relaxed text-muted">
                The typical pick itself: {signed(l.medianPct)}{l.noDividend === 0 ? ', with dividends' : `, dividends unknown for ${l.noDividend}`}.
                {l.gone > 0 && ` ${l.gone} stopped trading and ${l.gone === 1 ? 'counts at its' : 'count at their'} last price; a bankruptcy could be worse than that.`}
                {l.index.n > 0 && l.noIndex > 0 && ` ${l.noIndex} from markets without an index here.`}
              </p>
            </li>
          ))}
        </ul>
      )}
      {have.length > 0 && none.length > 0 && <Quiet>No results yet after {none.join(' and ').replace(/ and (?=.* and )/g, ', ')} months.</Quiet>}
    </>
  )
}

const TONE: Record<ProofStatus, string> = { better: 'bg-up', worse: 'bg-down', unclear: 'bg-muted', too_few: 'bg-muted' }

// Without a claim, a few words: the sentence on top has already said it in full.
const SHORT: Partial<Record<ProofStatus, string>> = { too_few: 'Too few to say.', unclear: 'Could be luck.' }

function Versus({ label, score: s, reach, missing }: { label: string; score: PickScore; reach: number; missing: string }) {
  if (s.n === 0 || s.medianPct === null)
    return <p className="mt-3 text-[13px] text-muted"><span className="font-medium text-text">{label}: </span>{missing}</p>
  const at = (v: number) => 50 + (v / reach) * 48
  return (
    <div className="mt-3">
      <p className="flex flex-wrap items-baseline justify-between gap-x-3 text-[13.5px]">
        <span className="font-medium text-text">{label}</span>
        <span className="text-text tabular-nums">{s.beat} of {s.n} did better</span>
      </p>
      <div className="relative mt-2 h-3" aria-hidden="true">
        <span className="absolute inset-x-0 top-1/2 h-px bg-border" />
        <span className="absolute top-0 left-1/2 h-3 w-px bg-muted" />
        {s.medianRange && <span className={cx('absolute top-1 h-1 rounded-full', TONE[s.status])} style={{ left: `${at(s.medianRange[0])}%`, right: `${100 - at(s.medianRange[1])}%` }} />}
        <span className={cx('absolute top-0.5 size-2 -translate-x-1/2 rounded-full ring-2 ring-surface', TONE[s.status])} style={{ left: `${at(s.medianPct)}%` }} />
      </div>
      <dl className="mt-1.5 text-[12.5px] leading-relaxed text-muted tabular-nums">
        <Gap name="Typical pick" value={s.medianPct} range={s.medianRange} />
        <Gap name="Average pick" value={s.averagePct} range={s.averageRange} />
      </dl>
      <p className="mt-1 text-[12.5px] leading-relaxed text-text">{SHORT[s.status] ?? s.text}</p>
    </div>
  )
}

const Gap = ({ name, value, range }: { name: string; value: number | null; range: [number, number] | null }) =>
  value === null ? null : (
    <div className="flex flex-wrap justify-between gap-x-3">
      <dt>{name}</dt>
      <dd><span className="text-text">{points(value)} points</span>{range ? `, 90% range ${points(range[0])} to ${points(range[1])}` : ', no range yet'}</dd>
    </div>
  )

const Picks = ({ picks }: { picks: IdeaPick[] }) => (
  <div className="max-h-[28rem] overflow-y-auto" tabIndex={0} role="group" aria-label="Every pick">
    <table className="w-full text-[13px] tabular-nums">
      <thead className="text-left text-[12px] text-muted">
        <tr><th className="pb-1 font-normal">First shown</th><th className="pb-1 text-right font-normal">Since then</th><th className="pb-1 pl-2 text-right font-normal">Its index</th></tr>
      </thead>
      <tbody className="divide-y divide-border">
        {picks.map((p) => (
          <tr key={`${p.symbol} ${p.pickedOn}`}>
            <td className="py-2 pr-2">
              <span className="flex flex-wrap items-center gap-x-1.5"><Link to={`/ideas/${encodeURIComponent(p.symbol)}`} className="inline-flex min-h-6 items-center font-medium text-text hover:underline">{p.name}</Link>
              {p.gone && <Badge tone="down">No longer trading</Badge>}</span>
              <span className="block text-[12px] text-muted">{fmtDay(p.pickedOn)}{p.price !== null && ` at ${fmtLocal(p.price, p.currency)}`}</span>
            </td>
            <td className="py-2 text-right">{p.to ? signed(p.changePct) : 'New'}</td>
            <td className="py-2 pl-2 text-right">{p.indexPct !== null ? signed(p.indexPct) : '—'}<span className="block text-[12px] text-muted">{p.index || 'None here'}</span></td>
          </tr>
        ))}
      </tbody>
    </table>
    <p className="py-2 text-[12px] text-muted">Prices only, without dividends.</p>
  </div>
)

const back = (t: VerdictTally) => (t.n === 0 ? 'none yet' : `${t.recovered} of ${t.n} came back`)

function Verdicts({ verdicts: v }: { verdicts: IdeaProof['verdicts'] }) {
  const lines = v.lines.filter((l) => l.temporary.n + l.lasting.n > 0)
  return (
    <div className="mt-3 border-t border-border pt-4">
      <h3 className="text-[15px] font-semibold text-text">Was the trouble really temporary?</h3>
      <Quiet>
        {v.count === 0
          ? 'No "Why is it down?" verdict has been given yet. Each one will be tested here.'
          : `${many(v.count, 'verdict')} from "Why is it down?" so far. ${v.waiting > 0 ? `${v.waiting} too young to test. ` : ''}${v.other > 0 ? `${v.other} never scored: undecided, or the stock was not far enough down.` : ''}`}
      </Quiet>
      {lines.map((l) => (
        <div key={l.months} className="mt-3 text-[13.5px]">
          <p className="font-medium text-text">After {l.months} months</p>
          <dl className="mt-1 grid max-w-md grid-cols-[auto_1fr] gap-x-4 text-muted tabular-nums">
            <dt>Called temporary</dt><dd className="text-text">{back(l.temporary)}</dd>
            <dt>Called lasting</dt><dd className="text-text">{back(l.lasting)}</dd>
          </dl>
          <p className="mt-1 text-[12.5px] text-text">{l.text}{l.range && l.differencePct !== null && ` Difference ${points(l.differencePct)} points, 90% range ${points(l.range[0])} to ${points(l.range[1])}.`}</p>
        </div>
      ))}
      <Fold title="How a verdict is tested"><p className="pb-1 text-[13px] leading-relaxed text-muted">{v.rule}</p></Fold>
    </div>
  )
}
