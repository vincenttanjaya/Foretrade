import { useState } from 'react'
import { Link } from 'react-router'
import { api } from '../../lib/api'
import { instrumentOf, onBinance, type VenueStatus } from '../../lib/binance'
import { cx } from '../../lib/cx'
import type { Asset } from '../../lib/types'
import { usePoll } from '../../lib/usePoll'
import { isStockPerp, perpVenue } from '../strategies/strategy'

/**
 * Which exchange prices this stock: a link to each when two do. Where Binance turns the server away it says so in one
 * line, and nothing at all when the operator left Binance out.
 */
export function VenueSwitch({ symbol, venue }: { symbol: string; venue?: Asset['venue'] }) {
  const base = instrumentOf(symbol)
  const here = onBinance(symbol, venue)
  const stock = here || isStockPerp(base)
  const [status, setStatus] = useState<VenueStatus | null>(null)
  usePoll(() => api.priceVenues().then((r) => setStatus(r.venues.find((v) => v.venue === 'binance-futures') ?? null), () => {}), 300_000, stock)
  if (!stock || !status) return null

  const other = status.also.find((a) => a.of === base)
  const home = perpVenue(base)
  if (other)
    return (
      <div className="flex w-full flex-wrap items-center gap-x-3 gap-y-1">
        <nav aria-label="Exchange that prices it" className="flex rounded-lg border border-border p-0.5">
          {[
            { to: base, label: home, on: !here },
            { to: other.symbol, label: 'Binance', on: here },
          ].map((x) => (
            <Link
              key={x.to}
              to={`/trade/${x.to}`}
              aria-current={x.on ? 'page' : undefined}
              className={cx(
                'inline-flex min-h-11 items-center rounded-md px-4 text-[13px] font-medium focus-visible:ring-2 focus-visible:ring-accent/40 focus-visible:outline-none',
                x.on ? 'bg-accent-soft text-accent-ink' : 'text-muted hover:text-text',
              )}
            >
              {x.label}
            </Link>
          ))}
        </nav>
        <p className="min-w-0 flex-1 basis-52 text-[11.5px] text-muted">
          {status.message ? `${status.message} ` : ''}Each exchange has its own price, funding and margin, so a position on one is separate from the other.
        </p>
      </div>
    )
  if (!status.message || status.state === 'off') return null
  return (
    <p className="w-full text-[11.5px] text-muted">
      {status.message} {here ? 'Prices from there are paused.' : `${base} is priced at ${home}.`}
    </p>
  )
}
