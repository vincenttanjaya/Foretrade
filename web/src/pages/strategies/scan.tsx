import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { useToast } from '../../components/toast'
import { AssetIcon } from '../../components/ui/AssetIcon'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { Card, CardHeader } from '../../components/ui/Card'
import { IconBell, IconX } from '../../components/ui/icons'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtPct, timeAgo } from '../../lib/format'
import { scans, type ScanGroup, type ScanRow, type StrategyScan } from '../../lib/scan'
import type { Strategy } from '../../lib/types'
import { usePoll } from '../../lib/usePoll'

const GROUPS: { value: ScanGroup; label: string; what: string }[] = [
  { value: 'us', label: 'US stocks', what: 'the US stock perpetuals' },
  { value: 'asia', label: 'Asian stocks', what: 'the Asian stock perpetuals' },
  { value: 'crypto', label: 'Coins', what: 'the coins' },
  { value: 'mine', label: 'Mine', what: 'your positions, alerts and strategies' },
]
const FIRST = 8 // signals shown before "Show all"
const signed = (x: number) => fmtPct(x, { sign: true, decimals: 1 })

const followed = (s: Strategy, symbol: string, on: boolean): Strategy => {
  if (symbol === s.spec.symbol) return { ...s, watching: on }
  const others = (s.follows ?? []).filter((x) => x !== symbol)
  return { ...s, follows: on ? [...others, symbol].sort() : others }
}

/** Where these rules are long or short now, market by market, and how they did there before. */
export function ScanCard({ s, onChange }: { s: Strategy; onChange: (update: (s: Strategy) => Strategy) => void }) {
  const { toast } = useToast()
  const [group, setGroup] = useState<ScanGroup>('us')
  const [scan, setScan] = useState<StrategyScan | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [pending, setPending] = useState<string[]>([]) // symbols whose follow is being saved
  const touched = useRef(false) // a scan started here wins over the stored one still loading
  const running = scan?.status === 'running'
  const follows = s.follows ?? []

  useEffect(() => {
    const ctrl = new AbortController()
    scans.latest(s.id, ctrl.signal).then(
      (last) => {
        if (!last || touched.current) return
        setScan(last)
        setGroup(last.group)
      },
      () => {}, // nothing stored to show: a new scan says what is wrong
    )
    return () => ctrl.abort()
  }, [s.id])

  usePoll(
    async () => {
      if (!scan) return
      try {
        const next = await scans.get(scan.id)
        setScan((cur) => (cur?.id === next.id && cur.status === 'running' ? next : cur))
        setError(null)
      } catch (err) {
        setError(errorMessage(err, 'The scan could not be read. Trying again.'))
      }
    },
    2000,
    running,
    scan?.id,
  )

  async function start() {
    touched.current = true
    setBusy(true)
    setError(null)
    try {
      setScan(await scans.start(s.id, group))
    } catch (err) {
      setError(errorMessage(err, 'The scan did not start. Please try again.'))
    } finally {
      setBusy(false)
    }
  }

  async function stop() {
    if (!scan) return
    setBusy(true)
    try {
      await scans.stop(scan.id)
      setScan(await scans.get(scan.id))
    } catch (err) {
      setError(errorMessage(err, 'The scan did not stop. Please try again.'))
    } finally {
      setBusy(false)
    }
  }

  async function follow(symbol: string, on: boolean) {
    setPending((p) => [...p, symbol])
    try {
      await (on ? scans.follow(s.id, symbol) : scans.unfollow(s.id, symbol))
      setScan((cur) => cur && { ...cur, rows: cur.rows.map((r) => (r.symbol === symbol ? { ...r, watching: on } : r)) })
      onChange((cur) => followed(cur, symbol, on))
      if (on) toast(`You will hear when these rules change side on ${symbol}.`)
    } catch (err) {
      toast(errorMessage(err, 'That did not go through. Please try again.'), 'error')
    } finally {
      setPending((p) => p.filter((x) => x !== symbol))
    }
  }

  const done = scan ? scan.rows.length + scan.failed.length : 0
  return (
    <Card className="mt-6">
      <CardHeader label="Other markets" title="Where are these rules in now?" />
      <div className="px-5 pb-5">
        <p className="-mt-1 mb-4 max-w-2xl text-[13.5px] leading-relaxed text-muted">
          Reads the saved rules on every market of a group: who they are long or short, since when, and how they did there before. Free.
        </p>
        <div className="flex flex-wrap items-center gap-3">
          <div role="group" aria-label="Markets" className="inline-flex rounded-lg border border-border bg-surface-2 p-0.5 max-sm:w-full">
            {GROUPS.map((g) => (
              <button
                key={g.value}
                type="button"
                aria-pressed={g.value === group}
                onClick={() => setGroup(g.value)}
                className={cx(
                  'h-11 flex-auto rounded-md px-2.5 text-[13.5px] font-medium whitespace-nowrap transition-colors sm:px-4',
                  g.value === group ? 'bg-surface text-text shadow-[0_1px_2px_rgb(0_0_0/0.08)]' : 'text-muted hover:text-text',
                )}
              >
                {g.label}
              </button>
            ))}
          </div>
          {running ? (
            <Button variant="secondary" className="h-11 max-sm:w-full" loading={busy} onClick={stop}>
              Stop
            </Button>
          ) : (
            <Button variant="primary" className="h-11 max-sm:w-full" loading={busy} onClick={start}>
              Scan
            </Button>
          )}
        </div>
        {error && (
          <p role="alert" className="mt-3 text-[13px] text-down">
            {error}
          </p>
        )}
        {scan && running && (
          <div className="mt-4">
            <p className="text-[13px] text-muted">
              Reading {GROUPS.find((g) => g.value === scan.group)?.what}: {done} of {scan.total}
            </p>
            <div role="progressbar" aria-label="Markets read" aria-valuemin={0} aria-valuemax={scan.total} aria-valuenow={done} className="mt-2 h-1.5 overflow-hidden rounded-full bg-surface-2">
              <div className="h-full rounded-full bg-accent transition-[width] duration-500" style={{ width: `${(100 * done) / Math.max(scan.total, 1)}%` }} />
            </div>
          </div>
        )}
        {follows.length > 0 && (
          <div className="mt-4 flex flex-wrap items-center gap-2 text-[13px] text-muted">
            <span>You hear about these rules on</span>
            <ul className="contents">
              {follows.map((symbol) => (
                <li key={symbol} className="inline-flex items-center rounded-full border border-border pl-3 font-mono text-[12.5px] text-text">
                  {symbol}
                  <button
                    type="button"
                    disabled={pending.includes(symbol)}
                    onClick={() => follow(symbol, false)}
                    aria-label={`Stop following ${symbol}`}
                    className="grid size-11 place-items-center rounded-full text-muted hover:text-text disabled:opacity-45"
                  >
                    <IconX size={13} />
                  </button>
                </li>
              ))}
            </ul>
          </div>
        )}
      </div>
      {scan && done > 0 && <Results key={scan.id} scan={scan} pending={pending} onFollow={follow} />}
    </Card>
  )
}

function Results({ scan, pending, onFollow }: { scan: StrategyScan; pending: string[]; onFollow: (symbol: string, on: boolean) => void }) {
  const [all, setAll] = useState(false)
  const signals = scan.rows.filter((r) => r.side !== 'flat')
  const flat = scan.rows.filter((r) => r.side === 'flat')
  const shown = all ? signals : signals.slice(0, FIRST)
  const row = (r: ScanRow) => <Row key={r.symbol} r={r} busy={pending.includes(r.symbol)} standsOut={!!scan.chance?.standOut.includes(r.symbol)} onFollow={(on) => onFollow(r.symbol, on)} />
  return (
    <div className="border-t border-border">
      {scan.status !== 'running' && (
        <div className="px-5 pt-5">
          <p className="max-w-3xl font-display text-[20px] leading-snug font-medium text-pretty text-text">{scan.read[0]}</p>
          {scan.read.slice(1).map((line) => (
            <p key={line} className="mt-1 max-w-3xl text-[14px] leading-relaxed text-pretty text-text">
              {line}
            </p>
          ))}
          <p className="mt-1.5 text-[12.5px] text-muted">
            {GROUPS.find((g) => g.value === scan.group)?.label}, {scan.interval} bars, read {timeAgo(scan.createdAt)}.
            {scan.status === 'stopped' && ` It stopped after ${scan.rows.length + scan.failed.length} of ${scan.total}.`} A new bar can change it.
          </p>
        </div>
      )}
      {signals.length > 0 && (
        <ul aria-label="Long or short now" className="mt-3 divide-y divide-border border-t border-border">
          {shown.map(row)}
        </ul>
      )}
      {signals.length > shown.length && (
        <div className="border-t border-border px-5 py-2">
          <Button variant="ghost" className="h-11" onClick={() => setAll(true)}>
            Show all {signals.length}
          </Button>
        </div>
      )}
      {flat.length > 0 && (
        <details className="border-t border-border">
          <summary className="tap mx-5 inline-flex min-h-11 cursor-pointer items-center text-[13.5px] font-medium text-text">Out of {flat.length} for now</summary>
          <ul aria-label="Flat now" className="divide-y divide-border border-t border-border">
            {flat.map(row)}
          </ul>
        </details>
      )}
      {scan.failed.length > 0 && (
        <div className="border-t border-border px-5 py-3 text-[13px] leading-relaxed text-muted">
          <span className="font-medium text-text">Not read:</span>
          <ul className="mt-1 space-y-0.5">
            {scan.failed.map((f) => (
              <li key={f.symbol}>
                <span className="font-mono text-text">{f.symbol}</span>. {f.reason}
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  )
}

function Row({ r, busy, standsOut, onFollow }: { r: ScanRow; busy: boolean; standsOut: boolean; onFollow: (on: boolean) => void }) {
  return (
    <li className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 px-5 py-2.5 md:grid-cols-[minmax(0,1.1fr)_minmax(0,1fr)_auto]">
      <Link to={`/trade/${r.symbol}`} aria-label={`Open the ${r.symbol} chart`} className="group flex min-h-11 min-w-0 items-center gap-3">
        <AssetIcon symbol={r.symbol} name={r.name} size={28} />
        <span className="min-w-0">
          <span className="flex items-center gap-2">
            <span className="font-medium text-text group-hover:underline">{r.symbol}</span>
            {r.side !== 'flat' && <Badge tone={r.side === 'long' ? 'up' : 'down'}>{r.side}</Badge>}
            {standsOut && <Badge tone="accent">Beyond luck</Badge>}
          </span>
          <span className="block text-[12.5px] leading-snug text-muted">
            {r.side === 'flat' ? (r.since ? `out since ${timeAgo(r.since)}` : 'no entry in its past') : r.since ? `since ${timeAgo(r.since)}` : ''}
            {r.movePct != null && `, ${signed(r.movePct)} ${r.movePct < 0 ? 'against it' : 'its way'}`}
          </span>
        </span>
      </Link>
      <p className="text-[12.5px] leading-snug text-muted max-md:col-span-2 max-md:row-start-2 max-md:pb-1 max-md:pl-10">
        {r.trades === 0 ? (
          'Never traded here'
        ) : (
          <>
            Before: <span className={cx('font-mono', r.totalReturnPct < 0 ? 'text-down' : 'text-up')}>{signed(r.totalReturnPct)}</span>, holding{' '}
            <span className="font-mono text-text">{signed(r.buyHoldReturnPct)}</span>, {r.trades} {r.trades === 1 ? 'trade' : 'trades'}
            {r.betterThanPct != null && `, better than ${Math.floor(r.betterThanPct)}% of random dates`}
            {r.betterThanPct === null && ', too few to tell luck from skill'}
          </>
        )}
      </p>
      <button
        type="button"
        disabled={busy}
        aria-pressed={r.watching}
        aria-label={`Notify me when ${r.symbol} changes`}
        title={r.watching ? 'Notifying you' : 'Notify me when it changes'}
        onClick={() => onFollow(!r.watching)}
        className={cx(
          'grid size-11 place-items-center rounded-lg transition-colors disabled:opacity-45',
          r.watching ? 'bg-accent-soft text-accent-ink' : 'text-muted hover:bg-surface-2 hover:text-text',
        )}
      >
        <IconBell size={18} />
      </button>
    </li>
  )
}
