// "How sure you were" in the journal: the answer on one trade, and all of them held against what happened.
import { useEffect, useState } from 'react'
import { Card, CardHeader } from '../../components/ui/Card'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtDate, fmtPct } from '../../lib/format'
import type { Account, JournalTrade } from '../../lib/journal'
import { saySure, WORKS, type Calibration, type SureLevel, type SureRow } from '../../lib/sure'
import { SureChips } from '../trade/HowSure'
import { RangeBar } from './parts'

/** What the user said about this trade. It can be said, changed or taken back until `sureUntil`; after that it stands. */
export function SureOnTrade({ trade: t, onSaved }: { trade: JournalTrade; onSaved: (t: JournalTrade) => void }) {
  const [now, setNow] = useState(Date.now)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const until = t.sureUntil ? Date.parse(t.sureUntil) : 0
  useEffect(() => {
    if (until <= Date.now()) return
    const timer = setTimeout(() => setNow(Date.now()), until - Date.now() + 50)
    return () => clearTimeout(timer)
  }, [until])
  const pct = t.sure?.pct ?? null
  const open = until > now

  const say = async (next: SureLevel | null) => {
    setBusy(true)
    setError('')
    try {
      onSaved((await saySure(t.id, next)).trade)
    } catch (err) {
      setError(errorMessage(err, 'Your answer could not be saved.'))
    } finally {
      setBusy(false)
    }
  }
  if (!open && pct == null) return null
  const result = t.status === 'closed' ? (t.pnl > 0 ? 'It did.' : 'It didn’t.') : t.status === 'open' ? 'It is still open.' : 'Its result isn’t known, so it doesn’t count.'
  return (
    <section aria-label="How sure you were" className="mb-6 border-b border-border pb-6">
      <h4 className="text-[15px] font-medium text-text">{open ? 'How sure are you?' : 'How sure you were'}</h4>
      {open ? (
        <>
          <p className="mt-0.5 mb-2.5 text-[12.5px] leading-relaxed text-muted">
            The chance that it {WORKS}. You can answer or change this until {fmtDate(t.sureUntil, { time: true })}. After that it stands.
          </p>
          <div className="sm:max-w-md">
            <SureChips label="How sure are you?" value={pct} disabled={busy} onChange={(p) => void say(p)} />
          </div>
        </>
      ) : (
        <p className="mt-1 text-[13.5px] leading-relaxed text-text">
          You gave it {pct === 80 ? 'an' : 'a'} {pct}% chance that it {WORKS}. {result}
        </p>
      )}
      {error && <p role="alert" className="mt-2 text-[12.5px] text-down">{error}</p>}
    </section>
  )
}

const VERDICT: Record<SureRow['verdict'], string> = {
  over: 'Less often than you said', under: 'More often than you said', fits: 'Close to what you said', unclear: 'Can’t say yet', early: 'Too few to say',
}
const pct = (n: number | null | undefined) => fmtPct(n, { decimals: 0 })
const trades = (n: number) => `${n} ${n === 1 ? 'trade' : 'trades'}`

/** Whether the user's confidence means anything: each answer against how often it came true. */
export function HowSureYouWere({ c, account }: { c: Calibration; account: Account }) {
  return (
    <Card className="mt-8 overflow-hidden">
      <CardHeader title="How sure you were" label={`${account === 'real' ? 'Real money' : 'Paper'} · ${trades(c.trades)}`} />
      {!c.all || !c.score ? <Early c={c} account={account} /> : (
        <>
          <div className="px-5 pb-5">
            <p className="font-display text-[21px] leading-snug font-medium text-text">{c.headline}</p>
            <p className="mt-1.5 text-[13.5px] leading-relaxed text-muted">{c.detail}</p>
          </div>
          <ul className="divide-y divide-border border-t border-border">
            {c.levels.map((r) => <Row key={r.said} row={r} title={`You said ${r.said}%`} />)}
            <Row row={c.all} title={`All together, ${pct(c.all.said)} on average`} />
          </ul>
          <p className="border-t border-border px-5 pt-4 text-[12.5px] leading-relaxed text-muted">
            The tall line is what you said, the dot is what happened, and the bar is the range the sample leaves open. With several answers side by side, one can be off by luck.
          </p>
          <Score s={c.score} />
        </>
      )}
      <Notes c={c} />
    </Card>
  )
}

function Early({ c, account }: { c: Calibration; account: Account }) {
  return (
    <p className="px-5 pb-5 text-[13.5px] leading-relaxed text-muted">
      {c.trades === 0 ? 'No closed trade has an answer yet.' : `${c.trades} closed ${c.trades === 1 ? 'trade has' : 'trades have'} an answer.`} From {c.need} on, this shows how often your trades worked when you said 50%, 70% or 90%.{' '}
      {account === 'paper' ? 'Tap how sure you are on the order ticket before you trade.' : 'Say how sure you are on an open trade’s page here, in the first hour after it opened.'}
    </p>
  )
}

function Row({ row: r, title }: { row: SureRow; title: string }) {
  const off = r.verdict === 'over' || r.verdict === 'under'
  return (
    <li className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 px-5 py-3.5 md:grid-cols-[minmax(0,3fr)_minmax(0,4fr)_11rem]">
      <div className="text-sm font-medium text-text">{title}</div>
      <div className={cx('text-right text-[12.5px] md:col-start-3 md:row-span-2 md:row-start-1', off ? 'font-medium text-text' : 'text-muted')}>{VERDICT[r.verdict]}</div>
      <div className="col-span-2 text-[12.5px] text-muted md:col-span-1 md:col-start-1 md:row-start-2">Worked {pct(r.rate.value)} ({r.worked} of {r.trades}), likely {pct(r.rate.low)} to {pct(r.rate.high)}</div>
      <div className="relative col-span-2 mt-2 md:col-span-1 md:col-start-2 md:row-span-2 md:row-start-1 md:mt-0">
        <RangeBar range={r.rate} min={0} max={100} mid={r.said} />
        <span aria-hidden="true" className="absolute -inset-y-0.5 w-0.5 -translate-x-1/2 rounded-full bg-ink" style={{ left: `${r.said}%` }} />
      </div>
    </li>
  )
}

const SCORE: Record<NonNullable<Calibration['score']>['verdict'], (need: number) => string> = {
  too_few: (need) => `It takes ${need} trades to say which of the two is better.`,
  ahead: () => 'Yours is better, by more than chance would explain: how sure you are tells you something about a trade.',
  no_edge: () => 'The two are too close to call: how sure you are has not told you more about a trade than your average does.',
  behind: () => 'Yours is worse, by more than chance would explain: so far, your average says more about a trade than how sure you feel.',
}

function Score({ s }: { s: NonNullable<Calibration['score']> }) {
  const [yours, average] = [s.brier.toFixed(3), s.average.toFixed(3)]
  return (
    <p className="px-5 pt-3 pb-5 text-[13.5px] leading-relaxed text-text">
      Your score is <span className="font-mono text-[13px] tabular-nums">{yours}</span>. Saying {pct(s.averagePct)}, your own average, every time would have scored <span className="font-mono text-[13px] tabular-nums">{average}</span>. Lower is better: 0 is always sure and always right, and always saying 50% scores 0.250. {SCORE[s.verdict](s.need)}
    </p>
  )
}

function Notes({ c }: { c: Calibration }) {
  const lines = [
    `A trade works when it ${WORKS}. Only closed trades with an answer count, and an answer can’t be changed once the result is known.`,
    c.open ? `${trades(c.open)} with an answer ${c.open === 1 ? 'is' : 'are'} still open and not counted.` : '',
    c.noResult ? `${trades(c.noResult)} with an answer ${c.noResult === 1 ? 'has' : 'have'} no known result and ${c.noResult === 1 ? 'is' : 'are'} left out.` : '',
    c.costsMissing ? `For ${trades(c.costsMissing)} some fees or the funding aren’t known, so a small win there may really be a loss.` : '',
  ].filter(Boolean)
  return <ul className="space-y-1 border-t border-border px-5 py-4 text-[12.5px] leading-relaxed text-muted">{lines.map((l) => <li key={l}>{l}</li>)}</ul>
}
