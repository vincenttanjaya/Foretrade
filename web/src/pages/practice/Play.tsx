import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { Button } from '../../components/ui/Button'
import { Card } from '../../components/ui/Card'
import { IconAlert } from '../../components/ui/icons'
import { Input, Label } from '../../components/ui/Input'
import { Tabs } from '../../components/ui/Tabs'
import { ApiError } from '../../lib/api'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtPct, fmtUsd } from '../../lib/format'
import { away, barWord, FILL_WORDS, fmtPx, marketLabel, merge, practice, type PracticeFill, type PracticeTerms, type Round, type Side, type Step } from '../../lib/practice'
import { quote, type Quote, type Size } from '../../lib/practiceQuote'
import { PracticeChart } from './PracticeChart'

const usd = (n: number) => fmtUsd(n, { decimals: Math.abs(n) >= 1000 ? 0 : 2 })
const tone = (n: number) => (n > 0 ? 'text-up' : n < 0 ? 'text-down' : '')
const amount = (text: string) => (text.trim() === '' ? null : Number(text.replace(',', '.')))

/** What just happened, in a sentence: the newest fill of the last step. */
export function said(f: PracticeFill): string {
  if (f.kind === 'open' || f.kind === 'add') return `${f.side === 'buy' ? 'Bought' : 'Sold'} ${usd(f.usd)} at ${fmtPx(f.price)}.`
  return `${FILL_WORDS[f.kind]} at ${fmtPx(f.price)}: ${fmtUsd(f.pnl, { sign: true })}.`
}

/** A round being played. `onChange` gets the round after every step; the last one is finished. */
export function Play({ round: r, onChange }: { round: Round; onChange: (r: Round) => void }) {
  const [busy, setBusy] = useState<Step['action'] | null>(null)
  const [error, setError] = useState('')
  const [note, setNote] = useState('')
  const [leverage, setLeverage] = useState(3)
  const [size, setSize] = useState<{ by: Size['by']; risk: string; margin: string }>({ by: 'risk', risk: String(r.riskRule ?? 1), margin: '25' })
  const [stopPct, setStopPct] = useState('5')
  const [targetPct, setTargetPct] = useState('')
  const [ending, setEnding] = useState(false)
  const sending = useRef(false) // a second tap before the first is answered must not send a second step
  const next = useRef<HTMLButtonElement>(null)

  const price = r.candles[r.candles.length - 1].c
  const p = r.position
  const picked: Size = { by: size.by, pct: amount(size.by === 'risk' ? size.risk : size.margin) ?? NaN }
  const order = (side: Side) => {
    const d = side === 'long' ? 1 : -1
    const [stop, target] = [amount(stopPct), amount(targetPct)]
    // An add keeps the levels the position has.
    return p ? { leverage: p.leverage, size: picked, stop: p.stop, target: p.target }
      : { leverage, size: picked, stop: stop == null ? null : away(price, stop, d === 1 ? -1 : 1), target: target == null ? null : away(price, target, d) }
  }
  const quotes: Record<Side, Quote> = { long: quote(r, 'long', order('long')), short: quote(r, 'short', order('short')) }

  async function send(step: Step) {
    if (sending.current) return
    sending.current = true
    setBusy(step.action)
    setError('')
    try {
      const now = merge(r, (await practice.step(r, step)).round)
      const news = now.fills.slice(r.fills.length)
      setNote(news.length ? news.map(said).join(' ') : step.action === 'levels' ? 'Stop and target saved.' : '')
      setEnding(false)
      onChange(now)
    } catch (err) {
      if (err instanceof ApiError && err.code === 'stale_round') {
        setNote('The round had moved on, here or on another device. This is where it stands.')
        await practice.round(r.id).then((x) => onChange(x.round), (e) => setError(errorMessage(e, 'The round could not be read again.')))
      } else setError(errorMessage(err, 'That did not go through. Try again.'))
    } finally {
      sending.current = false
      setBusy(null)
    }
  }
  const trade = (side: Side) => {
    const q = quotes[side]
    if (q.problem) return setError(q.problem)
    const o = order(side)
    // Space is for the next bar: it must not press Buy again.
    next.current?.focus({ preventScroll: true })
    void send({ action: side === 'long' ? 'buy' : 'sell', leverage: o.leverage, [size.by === 'risk' ? 'riskPct' : 'marginPct']: picked.pct, stop: o.stop, target: o.target })
  }
  const close = () => {
    next.current?.focus({ preventScroll: true })
    void send({ action: 'close' })
  }

  const keys = useRef<(e: KeyboardEvent) => void>(() => {})
  keys.current = (e) => {
    if (e.repeat || e.ctrlKey || e.metaKey || e.altKey) return
    const on = e.target instanceof HTMLElement ? e.target : null
    if (on?.closest('input, select, textarea, dialog')) return
    const key = e.key.toLowerCase()
    if (key === ' ') {
      if (on?.closest('button, a, summary')) return // it presses that one
      e.preventDefault()
      void send({ action: 'next' })
    } else if (key === 'b' && p?.side !== 'short') trade('long')
    else if (key === 's' && p?.side !== 'long') trade('short')
    else if (key === 'c' && p) close()
  }
  useEffect(() => {
    const f = (e: KeyboardEvent) => keys.current(e)
    document.addEventListener('keydown', f)
    return () => document.removeEventListener('keydown', f)
  }, [])

  const a = r.account!
  return (
    <div>
      <h1 className="sr-only">Practice round</h1>
      <div className="mb-3 flex flex-wrap items-center gap-x-4 gap-y-1 text-[13px] text-muted">
        <span className="font-medium text-text">
          {marketLabel(r.market)} · {barWord(r.barSize)} bars
        </span>
        <span>
          Bar <b className="font-mono font-medium text-text tabular-nums">{r.bar}</b> of {r.bars}
        </span>
        <span className="hidden md:inline">{r.scaled ? 'Prices start at 100.' : 'Real prices.'} What it is comes at the end.</span>
        <div className="ml-auto">
          {ending ? (
            <span className="flex items-center gap-2">
              <span className="text-text">{p ? 'Close and end it?' : 'End it here?'}</span>
              <Button size="sm" variant="danger" loading={busy === 'finish'} onClick={() => void send({ action: 'finish' })}>
                End round
              </Button>
              <Button size="sm" variant="ghost" onClick={() => setEnding(false)}>
                Go on
              </Button>
            </span>
          ) : (
            <Button size="sm" variant="ghost" onClick={() => setEnding(true)}>
              End early
            </Button>
          )}
        </div>
      </div>

      <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_330px] lg:items-start">
        <div className="min-w-0">
          <Card className="overflow-hidden pt-2">
            <PracticeChart round={r} />
          </Card>
          <div role="status" className={cx('min-h-6 pt-2 text-[13.5px]', note ? 'text-text' : 'text-muted')}>
            {note || (p ? '' : r.bar === 0 ? 'Set your stop and size, then trade, or look at the next bar.' : '')}
          </div>
          {error && (
            <p role="alert" className="flex items-start gap-2 pt-1 text-[13.5px] text-down">
              <IconAlert size={16} className="mt-0.5 shrink-0" />
              {error}
            </p>
          )}
          <dl className="mt-2 grid grid-cols-3 gap-x-4 gap-y-2 text-[13px] sm:grid-cols-5">
            <Fact label="Account" value={usd(a.equity)} />
            <Fact label="Result" value={fmtPct(a.returnPct, { sign: true })} className={tone(a.returnPct)} />
            <Fact label="Worst drop" value={fmtPct(-a.worstPct || 0, { decimals: 1 })} />
            <Fact label="Fees" value={fmtUsd(a.fees)} />
            <Fact label="Funding (est.)" value={fmtUsd(a.funding, { sign: true })} />
          </dl>
        </div>

        <div className="space-y-4">
          {p && <Position key={`${p.openBar}:${p.stop}:${p.target}`} round={r} busy={busy === 'levels'} onSave={(stop, target) => void send({ action: 'levels', stop, target })} />}
          <Card className="space-y-4 p-4">
            <h2 className="font-display text-[17px] font-medium">{p ? 'Add to it' : 'Your next trade'}</h2>
            {!p && (
              <div>
                <Label htmlFor="lev" className="flex justify-between">
                  Leverage <span className="font-mono text-text">{leverage}×</span>
                </Label>
                <input id="lev" type="range" min={1} max={r.terms.maxLeverage} value={leverage} onChange={(e) => setLeverage(Number(e.target.value))} className="h-11 w-full accent-[var(--accent)]" />
              </div>
            )}
            <div>
              <div className="mb-1.5 flex items-center justify-between gap-2">
                <span className="text-[13px] font-medium text-text">Size by</span>
                <Tabs aria-label="Size by" size="sm" value={size.by} onChange={(by) => setSize({ ...size, by })} items={[{ value: 'risk', label: 'What I can lose' }, { value: 'margin', label: 'Margin' }]} />
              </div>
              {size.by === 'risk' ? (
                <Percent label="Lost if the stop is hit" value={size.risk} onChange={(risk) => setSize({ ...size, risk })} hint={r.riskRule == null ? 'of the account' : `of the account. My rules: ${r.riskRule}%`} />
              ) : (
                <Percent label="Margin" value={size.margin} onChange={(margin) => setSize({ ...size, margin })} hint="of the account" />
              )}
            </div>
            {!p && (
              <div className="grid grid-cols-2 gap-3">
                <Percent label="Stop, away" value={stopPct} onChange={setStopPct} hint={stopPct.trim() ? 'from the price' : 'no stop'} />
                <Percent label="Target, away" value={targetPct} onChange={setTargetPct} hint={targetPct.trim() ? 'from the price' : 'no target'} />
              </div>
            )}
            <div className="space-y-2 border-t border-border pt-3 text-[13px]">
              {(p ? [p.side] : (['long', 'short'] as const)).map((side) => (
                <Preview key={side} side={side} quote={quotes[side]} add={!!p} />
              ))}
            </div>
          </Card>
          <Rules terms={r.terms} />
        </div>
      </div>

      {/* The thumb's row: it stays at the bottom of the screen while the page scrolls. */}
      <div className="sticky bottom-0 z-10 -mx-4 mt-4 -mb-6 border-t border-border bg-bg/95 px-4 py-2.5 backdrop-blur-md md:bottom-3 md:mx-0 md:mb-0 md:rounded-2xl md:border md:px-3">
        <div role="group" aria-label="Your move" className="mx-auto grid max-w-3xl grid-cols-[1.35fr_1fr_1fr_1fr] gap-2">
          <Move ref={next} hint="space" variant="primary" loading={busy === 'next'} onClick={() => void send({ action: 'next' })}>
            Next bar
          </Move>
          <Move hint="B" className="border-up/45! text-up!" loading={busy === 'buy'} disabled={p?.side === 'short'} onClick={() => trade('long')}>
            {p?.side === 'long' ? 'Add' : 'Buy'}
          </Move>
          <Move hint="S" className="border-down/45! text-down!" loading={busy === 'sell'} disabled={p?.side === 'long'} onClick={() => trade('short')}>
            {p?.side === 'short' ? 'Add' : 'Sell'}
          </Move>
          <Move hint="C" loading={busy === 'close'} disabled={!p} onClick={close}>
            Close
          </Move>
        </div>
      </div>
    </div>
  )
}

function Move({ hint, children, className, variant = 'secondary', ...rest }: Parameters<typeof Button>[0] & { hint: string }) {
  return (
    <Button size="lg" variant={variant} aria-keyshortcuts={hint === 'space' ? 'Space' : hint} className={cx('px-2! text-[14.5px]!', className)} {...rest}>
      <span className="truncate">{children}</span>
      <kbd aria-hidden="true" className="hidden rounded border border-current/25 px-1.5 font-mono text-[10.5px] font-normal opacity-70 lg:inline">
        {hint}
      </kbd>
    </Button>
  )
}

function Fact({ label, value, className }: { label: string; value: ReactNode; className?: string }) {
  return (
    <div className="min-w-0">
      <dt className="text-[12px] text-muted">{label}</dt>
      <dd className={cx('truncate font-mono text-[13.5px] tabular-nums', className)}>{value}</dd>
    </div>
  )
}

function Percent({ label, value, onChange, hint }: { label: string; value: string; onChange: (v: string) => void; hint: string }) {
  const id = useId()
  return (
    <div className="min-w-0">
      <Label htmlFor={id}>{label}</Label>
      <div className="relative">
        <Input id={id} inputMode="decimal" autoComplete="off" value={value} aria-describedby={`${id}-hint`} onChange={(e) => onChange(e.target.value)} className="h-11 pr-8 font-mono tabular-nums" />
        <span aria-hidden="true" className="absolute top-1/2 right-3 -translate-y-1/2 text-sm text-muted">%</span>
      </div>
      <p id={`${id}-hint`} className="mt-1 text-[12px] text-muted">{hint}</p>
    </div>
  )
}

/** What Buy and Sell would do. Marked "about": the order fills at the same close with the same rules, rounded for reading. */
function Preview({ side, quote: q, add }: { side: Side; quote: Quote; add: boolean }) {
  const name = side === 'long' ? 'Buy' : 'Sell'
  if (q.problem)
    return (
      <p className="text-muted">
        <b className="font-medium text-text">{name}:</b> {q.problem}
      </p>
    )
  return (
    <p className="leading-relaxed text-muted">
      <b className={cx('font-medium', side === 'long' ? 'text-up' : 'text-down')}>{name}</b> about <span className="font-mono text-text">{usd(q.usd)}</span> with{' '}
      <span className="font-mono text-text">{usd(q.margin)}</span> margin.{' '}
      {q.late ? (
        <span className="text-down">Liquidated near {fmtPx(q.liquidation)}, before the stop at {fmtPx(q.stop)}: it would not protect you.</span>
      ) : q.stop != null ? (
        <>
          Stop {fmtPx(q.stop)}, {add ? 'which costs this part' : 'which costs'} about {fmtPct(q.lossPct, { decimals: 1 })} of the account.
        </>
      ) : (
        <span className="text-down">No stop: this breaks your discipline score.</span>
      )}{' '}
      {q.liquidation != null && !q.late && <>Liquidated near {fmtPx(q.liquidation)}.</>}
    </p>
  )
}

function Position({ round: r, busy, onSave }: { round: Round; busy: boolean; onSave: (stop: number | null, target: number | null) => void }) {
  const p = r.position!
  const text = (n: number | null) => (n == null ? '' : String(n))
  const [stop, setStop] = useState(text(p.stop))
  const [target, setTarget] = useState(text(p.target))
  const changed = amount(stop) !== p.stop || amount(target) !== p.target
  const bad = [amount(stop), amount(target)].some((x) => x != null && !(x > 0))
  const d = p.side === 'long' ? 1 : -1
  const further = p.stop != null && (amount(stop) == null || d * (p.stop - amount(stop)!) > 0)
  return (
    <Card className="p-4">
      <div className="flex items-baseline justify-between gap-3">
        <h2 className="font-display text-[17px] font-medium">
          {p.side === 'long' ? 'Long' : 'Short'} {p.leverage}×
        </h2>
        <span className={cx('font-mono text-[14px] tabular-nums', tone(p.pnl))}>
          {fmtUsd(p.pnl, { sign: true })} ({fmtPct(p.pnlPct, { sign: true })})
        </span>
      </div>
      <dl className="mt-3 grid grid-cols-3 gap-x-3 gap-y-2">
        <Fact label="Average entry" value={fmtPx(p.entry)} />
        <Fact label="Position" value={usd(p.value)} />
        <Fact label="Margin" value={usd(p.margin)} />
        <Fact label="Liquidation" value={fmtPx(p.liquidation)} />
        <Fact label="At risk" value={fmtPct(p.riskPct)} className={r.riskRule != null && p.riskPct > r.riskRule * 1.001 ? 'text-down' : ''} />
      </dl>
      <form
        className="mt-3 grid grid-cols-[1fr_1fr_auto] items-end gap-2"
        onSubmit={(e) => {
          e.preventDefault()
          if (!bad) onSave(amount(stop), amount(target))
        }}
      >
        <div className="min-w-0">
          <Label htmlFor="stop">Stop</Label>
          <Input id="stop" inputMode="decimal" autoComplete="off" placeholder="none" value={stop} onChange={(e) => setStop(e.target.value)} className="h-11 font-mono tabular-nums" />
        </div>
        <div className="min-w-0">
          <Label htmlFor="target">Target</Label>
          <Input id="target" inputMode="decimal" autoComplete="off" placeholder="none" value={target} onChange={(e) => setTarget(e.target.value)} className="h-11 font-mono tabular-nums" />
        </div>
        <Button type="submit" variant="secondary" className="h-11" loading={busy} disabled={!changed || bad}>
          Save
        </Button>
      </form>
      {further && <p className="mt-2 text-[12.5px] text-down">That gives the trade more room to lose. It counts against your discipline.</p>}
    </Card>
  )
}

function Rules({ terms: t }: { terms: PracticeTerms }) {
  return (
    <div className="card px-4 pt-3 pb-1 text-[13px] leading-relaxed text-muted">
      <p>If one bar touches your stop and your target, the stop counts first. If a bar opens past your stop, you are out at the open, which is worse.</p>
      <details>
        <summary className="flex min-h-11 cursor-pointer items-center font-medium text-text">All the rules of a round</summary>
        <ul className="list-disc space-y-1.5 pb-3 pl-4">
          <li>
            Buy, Sell and Close fill at the last close, with {fmtPct(t.slippage * 100)} slippage and a {fmtPct(t.feeRate * 100, { decimals: 3 })} fee.
          </li>
          <li>
            Every round uses {t.venue}'s terms for large stocks: up to {t.maxLeverage}×, and the whole account stands behind a position. The market's own terms come at the end, because they would give it away.
          </li>
          <li>Funding is an estimate: {fmtPct(t.fundingPct, { decimals: 4 })} per 8 hours from longs to shorts, nights and weekends too.</li>
        </ul>
      </details>
    </div>
  )
}
