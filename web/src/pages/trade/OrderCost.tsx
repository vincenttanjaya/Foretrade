import { useEffect, useEffectEvent, useState, type ReactNode } from 'react'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtPrice, fmtUsd } from '../../lib/format'
import { fmtAge, fmtSmallPct, orderCost, type OrderCost as Cost } from '../../lib/orderCost'
import type { Side } from '../../lib/types'

const AGAIN = 15_000
const OLD = 60 // seconds: a book this old is worth a warning

/**
 * What this market order would cost on the real exchange now: the ticket's size walked through the public order book.
 * The paper fill doesn't use it. `leaving` is an order that only closes a position, so there is no way back to price.
 */
export function OrderCost({ symbol, side, notional, leverage, leaving = false }: { symbol: string; side: Side; notional: number; leverage: number; leaving?: boolean }) {
  const key = `${symbol} ${side} ${notional} ${leverage}`
  const [got, setGot] = useState<{ key: string; cost: Cost; at: number } | null>(null)
  const [failed, setFailed] = useState<{ key: string; message: string } | null>(null)
  const [, tick] = useState(0)

  const read = useEffectEvent((signal: AbortSignal) =>
    orderCost({ symbol, side, notional, leverage }, signal).then(
      (cost) => {
        setGot({ key, cost, at: Date.now() })
        setFailed(null)
      },
      (e) => {
        if (!signal.aborted) setFailed({ key, message: errorMessage(e) })
      },
    ),
  )
  useEffect(() => {
    const ctrl = new AbortController()
    const first = setTimeout(() => read(ctrl.signal), 400) // a slider sends its last stop only
    const again = setInterval(() => {
      if (!document.hidden) read(ctrl.signal)
    }, AGAIN)
    return () => {
      clearTimeout(first)
      clearInterval(again)
      ctrl.abort()
    }
  }, [key])
  useEffect(() => {
    const timer = setInterval(() => tick((n) => n + 1), 1000) // the age
    return () => clearInterval(timer)
  }, [])

  const cost = got?.cost.symbol === symbol && got.cost.side === side ? got.cost : null
  if (!cost) {
    const problem = failed?.key === key ? failed.message : ''
    return (
      <Box>
        <p className="mt-1 text-muted">{problem ? `Unknown: the cost couldn’t be read. ${problem}` : 'Reading the order book…'}</p>
      </Box>
    )
  }
  const { book, entry, roundTrip: trip } = cost
  const age = book ? book.ageSeconds + (Date.now() - got!.at) / 1000 : 0
  const usd = (n: number) => (n > 0 && n < 0.01 ? 'under $0.01' : fmtUsd(n))
  const both = (n: number, pct: number) => `${usd(n)} (${fmtSmallPct(pct)})`
  const tooBig = cost.fits === false
  return (
    <Box stale={got!.key !== key} venue={cost.venue} age={book && <span className={cx(age >= OLD && 'text-down')}>Order book {fmtAge(age)}</span>}>
      {trip && !leaving && (
        <p className="mt-1">
          In and straight out again: <strong className="font-semibold">{usd(trip.usd)}</strong>
          {trip.ofMarginPct != null && (leverage > 1 ? <>, or {fmtSmallPct(trip.ofMarginPct)} of your margin at {cost.leverage}×</> : <>, or {fmtSmallPct(trip.ofMarginPct)} of your money</>)}.
        </p>
      )}
      {tooBig && book && (
        <p className="mt-1 text-down">
          {cost.truncated
            ? `Too big to price: the best prices we can read hold ${fmtUsd(cost.fitsUsd, { decimals: 0 })} of it. More may sit behind them.`
            : `Too big for this order book: only ${fmtUsd(cost.fitsUsd, { decimals: 0 })} of it fits.`}
        </p>
      )}
      {cost.reason && !tooBig && !(leaving && entry) && <p className="mt-1 text-muted">{cost.reason}</p>}
      {cost.smallestUsd != null && <p className="mt-1 text-down">{cost.venue} doesn’t take orders this small. Its smallest is about {fmtUsd(cost.smallestUsd)}.</p>}
      {book && (
        <dl className="mt-2 space-y-1.5">
          <Line label="Spread">{`${book.spreadUsd < 1 ? `$${book.spreadUsd.toLocaleString('en-US', { maximumSignificantDigits: 3 })}` : fmtPrice(book.spreadUsd)} (${fmtSmallPct(book.spreadPct)})`}</Line>
          <Line label="Average fill">{entry ? fmtPrice(entry.avg) : 'Unknown'}</Line>
          <Line label="Slippage from mid">{entry ? both(entry.slippageUsd, entry.slippagePct) : 'Unknown'}</Line>
          <Line label={cost.feeEstimated ? 'Fee, estimated' : 'Fee'}>{cost.feeUsd != null && cost.feeRatePct != null ? both(cost.feeUsd, cost.feeRatePct) : 'Unknown'}</Line>
          {!leaving && (
            <>
              <Line label="In and out">{trip ? both(trip.usd, trip.pct) : 'Unknown'}</Line>
              <Line label="To break even">{trip ? `${fmtSmallPct(trip.breakEvenPct)} ${side === 'buy' ? 'up' : 'down'}` : 'Unknown'}</Line>
            </>
          )}
        </dl>
      )}
      <p className="mt-2 text-[12px] text-muted">
        {book ? 'This is what the real market would cost, before funding. ' : ''}Your paper order fills by its own simple model: 0.02% slippage, whatever the size.
      </p>
    </Box>
  )
}

function Box({ venue, age, stale = false, children }: { venue?: string; age?: ReactNode; stale?: boolean; children: ReactNode }) {
  return (
    <section aria-label="Cost on the real order book" className={cx('rounded-lg border border-border px-3 py-2.5 text-[12.5px] leading-relaxed text-text', stale && 'opacity-60')}>
      <div className="flex flex-wrap items-baseline justify-between gap-x-3">
        <h3 className="font-medium">Real cost{venue ? ` on ${venue}` : ''}</h3>
        {age && <span className="text-[12px] text-muted tabular-nums">{age}</span>}
      </div>
      {children}
    </section>
  )
}

function Line({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex items-baseline justify-between gap-3">
      <dt className="text-muted">{label}</dt>
      <dd className="text-right font-mono tabular-nums">{children}</dd>
    </div>
  )
}
