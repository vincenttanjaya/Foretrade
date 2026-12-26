// "How big?": the size that loses what the user chose when the stop is hit, for the paper account or for one elsewhere.
import { useEffect, useId, useState } from 'react'
import { Link } from 'react-router'
import { Badge } from '../../components/ui/Badge'
import { buttonClass } from '../../components/ui/Button'
import { Card, CardHeader } from '../../components/ui/Card'
import { Input, Label, Select } from '../../components/ui/Input'
import { useAssets } from '../../lib/assets'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtPct, fmtPrice, fmtQty, fmtUsd } from '../../lib/format'
import { plan, type SizeAnswer, type SizeRequest } from '../../lib/plan'
import { usePortfolio } from '../../lib/portfolio'
import type { Side } from '../../lib/types'
import { useSettled } from './RuleCheck'

const num = (s: string) => (s.trim() !== '' && Number(s) > 0 && Number.isFinite(Number(s)) ? Number(s) : undefined)
const usd = (x: number) => fmtUsd(x, { decimals: Math.abs(x) >= 100 ? 0 : 2 })

export function Sizer() {
  const id = useId()
  const { assets } = useAssets()
  const { portfolio } = usePortfolio()
  const [account, setAccount] = useState<'paper' | 'other'>('paper')
  const [symbol, setSymbol] = useState('NVDA')
  const [side, setSide] = useState<Side>('buy')
  const [f, setF] = useState({ risk: '1', entry: '', stop: '', leverage: '', equity: '', fee: '0.05', margin: 'isolated' as 'isolated' | 'shared' })
  const set = (patch: Partial<typeof f>) => setF((x) => ({ ...x, ...patch }))
  const [answer, setAnswer] = useState<SizeAnswer | null>(null)
  const [error, setError] = useState('')

  const other = account === 'other'
  const leveraged = other || portfolio?.mode === 'perp'
  const leverage = leveraged ? num(f.leverage || (other ? '10' : '5')) : undefined
  const risk = num(f.risk)
  const ask: SizeRequest | null =
    risk && risk <= 100 && (!other || num(f.equity))
      ? {
          symbol, side, riskPct: risk, entry: num(f.entry), stopLoss: num(f.stop), leverage: leverage && Math.round(leverage),
          ...(other && { equity: num(f.equity), feePct: Number(f.fee) >= 0 ? Number(f.fee) : undefined, margin: f.margin }),
        }
      : null
  const asked = useSettled(ask ? JSON.stringify(ask) : '')
  useEffect(() => {
    setError('')
    if (!asked) return setAnswer(null)
    const ctl = new AbortController()
    plan.size(JSON.parse(asked) as SizeRequest, ctl.signal).then(
      (a) => !ctl.signal.aborted && setAnswer(a),
      (err) => {
        if (ctl.signal.aborted) return
        setAnswer(null)
        setError(errorMessage(err, 'The size couldn’t be worked out. Please try again.'))
      },
    )
    return () => ctl.abort()
  }, [asked])

  const names = [...new Set([symbol, ...assets.map((a) => a.symbol)])]
  const s = ask ? answer?.size : null
  const field = (key: 'risk' | 'entry' | 'stop' | 'leverage' | 'equity' | 'fee', label: string, placeholder?: string) => (
    <div className="min-w-0">
      <Label htmlFor={`${id}-${key}`}>{label}</Label>
      <Input
        id={`${id}-${key}`}
        type="number"
        inputMode="decimal"
        min={0}
        step="any"
        placeholder={placeholder}
        value={f[key]}
        onChange={(e) => set({ [key]: e.target.value })}
        className="h-11 font-mono tabular-nums"
      />
    </div>
  )

  return (
    <Card className="mt-6">
      <CardHeader label="Position size" title="How big?" actions={<Badge tone={other ? 'accent' : 'neutral'}>{other ? 'Calculation only' : 'Paper'}</Badge>} />
      <div className="space-y-4 px-5 pb-5">
        <div role="group" aria-label="Account" className="grid max-w-md grid-cols-2 rounded-lg border border-border bg-surface-2 p-0.5">
          {(['paper', 'other'] as const).map((a) => (
            <button
              key={a}
              type="button"
              aria-pressed={account === a}
              onClick={() => setAccount(a)}
              className={cx('min-h-11 rounded-md text-[13px] font-medium transition-colors', account === a ? 'bg-surface text-text shadow-[0_1px_2px_rgb(0_0_0/0.08)]' : 'text-muted hover:text-text')}
            >
              {a === 'paper' ? 'Paper account' : 'Another account'}
            </button>
          ))}
        </div>
        {other && (
          <p className="text-[12.5px] leading-snug text-muted">
            For an account on an exchange. Foretrade can’t see it and sends nothing there: type its equity, and check the numbers on the exchange before you trade.
          </p>
        )}
        <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
          <div className="min-w-0">
            <Label htmlFor={`${id}-symbol`}>Symbol</Label>
            <Select id={`${id}-symbol`} value={symbol} onChange={(e) => setSymbol(e.target.value)} className="h-11">
              {names.map((n) => (
                <option key={n}>{n}</option>
              ))}
            </Select>
          </div>
          <div className="min-w-0">
            <Label htmlFor={`${id}-side`}>Side</Label>
            <Select id={`${id}-side`} value={side} onChange={(e) => setSide(e.target.value as Side)} className="h-11">
              <option value="buy">Long</option>
              <option value="sell">Short</option>
            </Select>
          </div>
          {field('risk', 'Lose at most (%)')}
          {field('stop', 'Stop loss', 'Price')}
          {field('entry', 'Entry', answer ? fmtPrice(answer.entry) : 'Now')}
          {leveraged && field('leverage', 'Leverage (×)', other ? '10' : '5')}
          {other && field('equity', 'Equity (USD)', 'e.g. 2500')}
          {other && field('fee', 'Fee per fill (%)')}
          {other && (
            <div className="min-w-0">
              <Label htmlFor={`${id}-margin`}>Margin</Label>
              <Select id={`${id}-margin`} value={f.margin} onChange={(e) => set({ margin: e.target.value as typeof f.margin })} className="h-11">
                <option value="isolated">Isolated</option>
                <option value="shared">Cross</option>
              </Select>
            </div>
          )}
        </div>
        <div role="status" className="space-y-3">
          {error && <p className="text-[13px] text-down">{error}</p>}
          {!ask && <p className="text-[13px] text-muted">{other && !num(f.equity) ? 'Type the account’s equity to size from it.' : 'Enter a share of your equity over 0% and up to 100%.'}</p>}
          {ask && answer && !s && (
            <div>
              <p className="text-[13px] leading-snug text-muted">
                Set a stop to get a size.
                {answer.range && ` ${symbol} moves about ${fmtUsd(answer.range.usd, { decimals: 2 })} (${fmtPct(answer.range.pct, { decimals: 1 })}) on an average day; a stop closer than that is often hit by noise.`}
              </p>
              <div className="mt-2 flex flex-wrap gap-2">
                {answer.stops.map((x) => (
                  <button
                    key={x.ranges}
                    type="button"
                    onClick={() => set({ stop: String(x.price) })}
                    className="min-h-11 rounded-md border border-border px-3 text-[13px] text-text transition-colors hover:border-muted/50 hover:bg-surface-2"
                  >
                    <span className="font-mono tabular-nums">{fmtPrice(x.price)}</span>{' '}
                    <span className="text-muted">
                      {x.ranges} average {x.ranges === 1 ? 'day' : 'days'}, {fmtPct(x.pct, { decimals: 1 })}
                    </span>
                  </button>
                ))}
              </div>
            </div>
          )}
          {ask && answer && s && (
            <>
              <dl className="grid grid-cols-2 gap-px overflow-hidden rounded-lg border border-border bg-border md:grid-cols-4">
                <Fact label="Size">
                  {usd(s.notional)}
                  <small>
                    {fmtQty(s.qty)} {symbol}
                  </small>
                </Fact>
                <Fact label="Loss at the stop">
                  {usd(s.riskUsd)}
                  <small>{usd(s.costs)} fees, slippage</small>
                </Fact>
                <Fact label={s.leverage > 0 ? `Margin at ${s.leverage}×` : 'Stop distance'}>
                  {s.leverage > 0 ? usd(s.margin) : fmtPct(s.stopPct, { decimals: 1 })}
                  {s.leverage > 0 && <small>of {usd(answer.equity)} equity</small>}
                </Fact>
                <Fact label={s.leverage > 0 ? 'Est. liquidation' : 'Equity'}>
                  {s.leverage > 0 ? (s.liquidation == null ? 'None' : fmtPrice(s.liquidation)) : usd(answer.equity)}
                  {s.leverage > 0 && <small>stop {fmtPct(s.stopPct, { decimals: 1 })} away</small>}
                </Fact>
              </dl>
              {s.warning && <p className="text-[13px] leading-snug text-down">{s.warning}</p>}
              {!other && (
                <Link to={`/trade/${encodeURIComponent(symbol)}?side=${side}`} className={buttonClass('secondary', 'lg')}>
                  Open the {symbol} ticket
                </Link>
              )}
            </>
          )}
          {ask && leveraged && s && (
            <p className="text-[12px] leading-snug text-muted">
              Liquidation is an estimate on published perpetual margin tiers, before funding{other ? '. Your exchange’s own number is the one that counts' : ''}.
            </p>
          )}
        </div>
      </div>
    </Card>
  )
}

function Fact({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="min-w-0 bg-surface px-3 py-2.5">
      <dt className="label">{label}</dt>
      <dd className="mt-1 font-mono text-[15px] text-text tabular-nums [&_small]:block [&_small]:truncate [&_small]:text-[11.5px] [&_small]:text-muted">{children}</dd>
    </div>
  )
}
