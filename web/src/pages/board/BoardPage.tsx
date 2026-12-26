import { useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { PageHeader } from '../../components/layout/AppShell'
import { AssetIcon } from '../../components/ui/AssetIcon'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { EmptyState } from '../../components/ui/EmptyState'
import { IconAlert } from '../../components/ui/icons'
import { Input, Select } from '../../components/ui/Input'
import { PriceChange } from '../../components/ui/PriceChange'
import { Skeleton } from '../../components/ui/Spinner'
import { Tabs } from '../../components/ui/Tabs'
import { instrumentOf } from '../../lib/binance'
import { board, daysAway, filterRows, firstOrder, sortRows, SORTS, untilChange, venueName, type Board, type BoardRow, type Filter, type Order, type SortKey, type WhyField } from '../../lib/board'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { fmtDate, fmtPct, fmtPrice, fmtUsd } from '../../lib/format'
import { usePoll } from '../../lib/usePoll'

const POLL_MS = 30_000

/** "/board": every stock, ETF and index perp on PopDEX and Binance side by side, read-only. */
export function BoardPage() {
  const [data, setData] = useState<Board | null>(null)
  const [error, setError] = useState('')
  const sent = useRef(0) // a slow read answered after a newer one is dropped
  const [params, setParams] = useSearchParams()

  async function load() {
    const n = ++sent.current
    try {
      const got = await board()
      if (n !== sent.current) return
      setData(got)
      setError('')
    } catch (err) {
      if (n === sent.current) setError(errorMessage(err, "Couldn't load the board."))
    }
  }
  usePoll(load, POLL_MS)

  // The choices live in the address, so going back from a trade page keeps them.
  const pick = <T extends string>(name: string, of: readonly T[], otherwise: T) => of.find((v) => v === params.get(name)) ?? otherwise
  const filter: Filter = {
    q: params.get('q') ?? '',
    region: pick('region', ['all', 'us', 'asia'], 'all'),
    venue: pick('venue', ['all', 'popdex', 'binance-futures'], 'all'),
    open: params.has('open'),
    mine: params.has('mine'),
  }
  const sort = pick<SortKey>('sort', SORTS.map((s) => s.key), 'volume')
  const order = pick<Order>('order', ['high', 'low'], firstOrder(sort))
  const set = (change: Record<string, string>) =>
    setParams(
      (old) => {
        const next = new URLSearchParams(old)
        for (const [k, v] of Object.entries(change)) v ? next.set(k, v) : next.delete(k)
        return next
      },
      { replace: true },
    )
  const sortBy = (key: SortKey) => set({ sort: key, order: key === sort ? (order === 'high' ? 'low' : 'high') : '' })

  const rows = data ? sortRows(filterRows(data.rows, filter), sort, order) : []
  const now = data ? Date.parse(data.at) : 0
  return (
    <div className="mx-auto max-w-7xl px-4 pt-5 pb-8 md:px-8 md:py-10">
      <PageHeader
        title="Stock perps"
        subtitle="Every US and Asian stock, ETF and index perp on PopDEX and Binance. See how close the most leverage puts you to liquidation before you pick one."
      />
      {!data && error ? (
        <EmptyState
          icon={<IconAlert size={20} />}
          title="Couldn't load the board."
          description={error}
          action={
            <Button variant="secondary" className="min-h-11" onClick={load}>
              Try again
            </Button>
          }
        />
      ) : !data ? (
        <div className="space-y-3" role="status" aria-label="Loading">
          <Skeleton className="h-24 rounded-[14px]" />
          <Skeleton className="h-96 rounded-[14px]" />
        </div>
      ) : (
        <>
          <Controls filter={filter} set={set} sort={sort} order={order} sortBy={sortBy} />
          <div role="status" className="space-y-1 text-[13px] text-muted">
            {error && <p>Couldn't refresh. These numbers are from {new Date(data.at).toLocaleTimeString()}. Trying again.</p>}
            {data.venues.filter((v) => !v.ok).map((v) => (
              <p key={v.venue}>{v.message}</p>
            ))}
            {data.reading > 0 && <p>Past days are still being read for {data.reading} of {data.rows.length}. This takes a few minutes after a restart.</p>}
            <p>
              {rows.length} of {data.rows.length} perps
            </p>
          </div>
          {rows.length ? (
            <>
              <Table rows={rows} now={now} sort={sort} order={order} sortBy={sortBy} />
              <ul className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-2 xl:hidden">
                {rows.map((r) => (
                  <Card key={r.venue + r.symbol} r={r} now={now} />
                ))}
              </ul>
            </>
          ) : (
            <EmptyState
              className="mt-4"
              title="Nothing matches"
              description={filter.mine ? 'Nothing you hold or watch is in this list.' : 'Try fewer filters.'}
              action={
                <Button variant="secondary" className="min-h-11" onClick={() => set({ q: '', region: '', venue: '', open: '', mine: '' })}>
                  Clear filters
                </Button>
              }
            />
          )}
          <Notes />
        </>
      )}
    </div>
  )
}

function Controls({ filter, set, sort, order, sortBy }: { filter: Filter; set: (change: Record<string, string>) => void; sort: SortKey; order: Order; sortBy: (key: SortKey) => void }) {
  const words: [string, string] = sort === 'name' ? ['Z to A', 'A to Z'] : ['Highest first', 'Lowest first']
  return (
    <div className="mb-4 flex flex-wrap items-center gap-2">
      <Input type="search" aria-label="Search perps" placeholder="Search a stock" value={filter.q} onChange={(e) => set({ q: e.target.value })} className="md:max-w-56" />
      <Tabs aria-label="Region" value={filter.region} onChange={(region) => set({ region: region === 'all' ? '' : region })} items={[{ value: 'all', label: 'All' }, { value: 'us', label: 'US' }, { value: 'asia', label: 'Asia' }]} />
      <Toggle on={filter.open} onClick={() => set({ open: filter.open ? '' : '1' })}>
        Open now
      </Toggle>
      <Tabs
        aria-label="Exchange"
        value={filter.venue}
        onChange={(venue) => set({ venue: venue === 'all' ? '' : venue })}
        items={[{ value: 'all', label: 'Both' }, { value: 'popdex', label: 'PopDEX' }, { value: 'binance-futures', label: 'Binance' }]}
      />
      <Toggle on={filter.mine} onClick={() => set({ mine: filter.mine ? '' : '1' })}>
        Mine
      </Toggle>
      <div className="flex w-full items-center gap-2 xl:hidden">
        <Select aria-label="Sort by" value={sort} onChange={(e) => set({ sort: e.target.value, order: '' })} className="min-w-0 flex-1 md:max-w-56">
          {SORTS.map((s) => (
            <option key={s.key} value={s.key}>
              {s.label}
            </option>
          ))}
        </Select>
        <Button variant="secondary" className="min-h-11 md:min-h-10" onClick={() => sortBy(sort)}>
          {words[order === 'high' ? 0 : 1]}
        </Button>
      </div>
    </div>
  )
}

function Toggle({ on, onClick, children }: { on: boolean; onClick: () => void; children: string }) {
  return (
    <button
      type="button"
      aria-pressed={on}
      onClick={onClick}
      className={cx(
        'h-9 rounded-lg border px-3 text-[13px] font-medium whitespace-nowrap transition-colors duration-150 pointer-coarse:h-11',
        on ? 'border-accent bg-accent-soft text-accent-ink' : 'border-border bg-surface text-muted hover:text-text',
      )}
    >
      {children}
    </button>
  )
}

/** A dash that says why: on hover, and to a screen reader. The phone's card lists the reasons under it. */
function Unknown({ why }: { why?: string }) {
  return (
    <span title={why} className="text-muted">
      <span aria-hidden="true">—</span>
      <span className="sr-only">Unknown. {why}</span>
    </span>
  )
}

const signed = (n: number, decimals: number) => fmtPct(n, { sign: true, decimals })
const compact = (n: number) => fmtUsd(n, { compact: true })
const times = (n: number) => `${n < 10 ? n.toFixed(1) : Math.round(n)}`
const path = (r: BoardRow) => `/trade/${encodeURIComponent(r.symbol)}`
const sessionWord = { open: 'Open', closed: 'Closed', unknown: 'Unknown' } as const

function Marks({ r }: { r: BoardRow }) {
  return (
    <>
      {r.real && <Badge tone="accent">Real trade</Badge>}
      {r.paper && <Badge tone="outline">Paper trade</Badge>}
      {r.watched && !r.real && !r.paper && <Badge>Watched</Badge>}
    </>
  )
}

const COLUMNS: { key: SortKey; label: string }[] = [
  { key: 'price', label: 'Price' },
  { key: 'change', label: '24h' },
  { key: 'volume', label: 'Volume' },
  { key: 'interest', label: 'Open int.' },
  { key: 'funding', label: 'Funding' },
  { key: 'leverage', label: 'Max lev.' },
  { key: 'room', label: 'Liquidation at max' },
  { key: 'basis', label: 'Vs last close' },
]

function Table({ rows, now, sort, order, sortBy }: { rows: BoardRow[]; now: number; sort: SortKey; order: Order; sortBy: (key: SortKey) => void }) {
  const head = (key: SortKey, label: string, left = false) => (
    <th key={key} scope="col" aria-sort={sort === key ? (order === 'high' ? 'descending' : 'ascending') : 'none'} className={cx('p-0 font-medium', left ? 'text-left' : 'text-right')}>
      <button type="button" onClick={() => sortBy(key)} className={cx('min-h-10 px-3 whitespace-nowrap hover:text-text pointer-coarse:min-h-11', sort === key && 'text-text')}>
        {label}
        <span aria-hidden="true" className="inline-block w-3 text-right">
          {sort === key && (order === 'high' ? '↓' : '↑')}
        </span>
      </button>
    </th>
  )
  const cell = 'px-3 py-2.5 text-right font-mono whitespace-nowrap tabular-nums'
  const small = 'block text-[11.5px] text-muted'
  return (
    <div className="mt-3 hidden rounded-[14px] border border-border bg-surface xl:block">
      <table className="w-full text-[13px]">
        <thead className="border-b border-border text-[12px] text-muted">
          <tr>
            {head('name', 'Perp', true)}
            {COLUMNS.map((c) => head(c.key, c.label))}
            <th scope="col" className="px-3 text-right font-medium">
              Stock market
            </th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => {
            const away = daysAway(r)
            return (
              <tr key={r.venue + r.symbol} className="relative border-b border-border last:border-0 hover:bg-surface-2">
                <th scope="row" className="px-3 py-2.5 text-left font-normal">
                  <div className="flex items-center gap-3">
                    <AssetIcon symbol={r.symbol} name={r.name} size={28} />
                    <div className="min-w-0">
                      <div className="flex items-center gap-2">
                        {/* The link covers its row. */}
                        <Link to={path(r)} className="font-medium text-text after:absolute after:inset-0">
                          {instrumentOf(r.symbol)}
                        </Link>
                        <span className="text-[12px] text-muted">{venueName(r.venue)}</span>
                        <Marks r={r} />
                      </div>
                      <div className="max-w-52 truncate text-[12px] text-muted">{r.name}</div>
                    </div>
                  </div>
                </th>
                <td className={cell}>{r.price != null ? fmtPrice(r.price) : <Unknown why={r.why.price} />}</td>
                <td className={cell}>{r.changePct != null ? <PriceChange value={r.changePct} /> : <Unknown why={r.why.changePct} />}</td>
                <td className={cell}>{r.volumeUsd != null ? compact(r.volumeUsd) : <Unknown why={r.why.volumeUsd} />}</td>
                <td className={cell}>{r.openInterestUsd != null ? compact(r.openInterestUsd) : <Unknown why={r.why.openInterestUsd} />}</td>
                <td className={cell}>
                  {r.fundingDayPct != null ? signed(r.fundingDayPct, 3) : <Unknown why={r.why.funding} />}
                  <span className={small}>{r.fundingYearPct != null && `${signed(r.fundingYearPct, 1)} a year`}</span>
                </td>
                <td className={cell}>
                  {r.maxLeverage != null ? `${r.maxLeverage}×` : <Unknown why={r.why.maxLeverage} />}
                  <span className={small}>{r.maxLeverageUsd != null && `${r.termsEstimated ? 'estimated' : `to ${compact(r.maxLeverageUsd)}`}`}</span>
                </td>
                <td className={cell} title={r.sessionsPast != null ? `It fell that far on ${r.sessionsPast} of the last ${r.sessions} days.` : undefined}>
                  {r.liquidationPct != null ? `${r.termsEstimated ? '≈ ' : ''}−${r.liquidationPct.toFixed(1)}%` : <Unknown why={r.why.liquidationPct} />}
                  <span className={cx(small, away != null && away < 1 && 'text-down')}>{away != null ? `${times(away)} normal days` : <Unknown why={r.why.normalDayPct ?? r.why.liquidationPct} />}</span>
                </td>
                <td className={cell}>
                  {r.basisPct != null ? signed(r.basisPct, 2) : <Unknown why={r.why.basisPct} />}
                  <span className={small}>{r.basisPct != null && fmtDate(r.basisDay).replace(/, \d+$/, '')}</span>
                </td>
                <td className="px-3 py-2.5 text-right whitespace-nowrap">
                  {r.session === 'unknown' ? <Unknown why={r.why.session} /> : <span className={r.session === 'open' ? 'text-up' : 'text-muted'}>{sessionWord[r.session]}</span>}
                  <span className={small}>{untilChange(r, now)}</span>
                </td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

/** One perp on a phone: price first, then six numbers, then what the most leverage means in days. */
function Card({ r, now }: { r: BoardRow; now: number }) {
  const away = daysAway(r)
  const fact = (label: string, value: string | false, field: WhyField, sub?: string) => (
    <div className="min-w-0">
      <dt className="text-[11.5px] text-muted">{label}</dt>
      <dd className="font-mono text-[13px] tabular-nums">
        {value || <Unknown why={r.why[field]} />}
        {value && sub && <span className="block text-[11.5px] text-muted">{sub}</span>}
      </dd>
    </div>
  )
  const reasons = [...new Set(Object.values(r.why))]
  return (
    <li className="relative min-w-0 rounded-[14px] border border-border bg-surface p-3.5">
      <div className="flex items-start justify-between gap-3">
        <div className="flex min-w-0 items-center gap-2.5">
          <AssetIcon symbol={r.symbol} name={r.name} size={32} />
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-x-2">
              <Link to={path(r)} className="font-medium text-text after:absolute after:inset-0">
                {instrumentOf(r.symbol)}
              </Link>
              <span className="text-[12px] text-muted">{venueName(r.venue)}</span>
              <Marks r={r} />
            </div>
            <div className="truncate text-[12.5px] text-muted">{r.name}</div>
          </div>
        </div>
        <div className="shrink-0 text-right font-mono text-sm tabular-nums">
          <div>{r.price != null ? fmtPrice(r.price) : <Unknown why={r.why.price} />}</div>
          <div className="text-[12.5px]">{r.changePct != null ? <PriceChange value={r.changePct} /> : <Unknown why={r.why.changePct} />}</div>
        </div>
      </div>
      <dl className="mt-3 grid grid-cols-3 gap-x-3 gap-y-2">
        {fact('Volume', r.volumeUsd != null && compact(r.volumeUsd), 'volumeUsd')}
        {fact('Open interest', r.openInterestUsd != null && compact(r.openInterestUsd), 'openInterestUsd')}
        {fact('Vs last close', r.basisPct != null && signed(r.basisPct, 2), 'basisPct')}
        {fact('Funding a day', r.fundingDayPct != null && signed(r.fundingDayPct, 3), 'funding', r.fundingYearPct != null ? `${signed(r.fundingYearPct, 1)} a year` : '')}
        {fact('Max leverage', r.maxLeverage != null && `${r.maxLeverage}×`, 'maxLeverage', r.termsEstimated ? 'estimated' : r.maxLeverageUsd != null ? `to ${compact(r.maxLeverageUsd)}` : '')}
        {fact('Stock market', r.session !== 'unknown' && sessionWord[r.session], 'session', untilChange(r, now))}
      </dl>
      <p className="mt-2.5 text-[12.5px] leading-relaxed text-muted">
        {r.liquidationPct == null ? (
          'How far liquidation is at the most leverage: unknown.'
        ) : (
          <>
            A long at {r.maxLeverage}× is liquidated {r.termsEstimated && 'about '}{r.liquidationPct.toFixed(1)}% down
            {away != null ? (
              <>
                , <span className={cx('font-medium', away < 1 ? 'text-down' : 'text-text')}>{times(away)} normal days</span> away{r.normalDayOf === 'perp' && ', by the perp’s own days'}. {r.sessionsPast != null && `It fell that far on ${r.sessionsPast} of the last ${r.sessions} days.`}
              </>
            ) : (
              '. How that compares to a normal day is unknown.'
            )}
          </>
        )}
      </p>
      {reasons.length > 0 && (
        <details className="relative z-10 text-[12.5px] text-muted">
          <summary className="flex min-h-11 w-fit cursor-pointer items-center text-accent-ink">Why some are unknown</summary>
          <ul className="space-y-1 pb-1">
            {reasons.map((why) => (
              <li key={why}>{why}</li>
            ))}
          </ul>
        </details>
      )}
    </li>
  )
}

function Notes() {
  const notes: [string, string][] = [
    ['Liquidation at max', 'How far the price must fall to liquidate a small long at the most leverage, with only its own margin behind it.'],
    ['Normal days', 'That distance divided by the stock’s usual daily move: the middle one of its last 60 daily moves. Below 1, an ordinary day can end the trade. Where we know no stock behind a perp, the days are the perp’s own.'],
    ['Funding', 'What a long pays a short at the latest rate. Below zero, the short pays. A year is that day times 365; the rate changes all the time.'],
    ['Vs last close', 'The perp’s price against the stock’s last finished session, in dollars at today’s exchange rate. While the stock trades, part of it is today’s move.'],
    ['Stock market', 'Whether the exchange the stock itself trades on is open. The perp trades around the clock.'],
    ['Mine', 'Perps you hold on paper or for real, and stocks on your watchlists. A real trade marks the stock on both exchanges.'],
  ]
  return (
    <details className="mt-6 text-[13px] text-muted">
      <summary className="flex min-h-11 w-fit cursor-pointer items-center font-medium text-text">What the columns mean</summary>
      <dl className="max-w-3xl space-y-2">
        {notes.map(([word, means]) => (
          <div key={word}>
            <dt className="inline font-medium text-text">{word}. </dt>
            <dd className="inline">{means}</dd>
          </div>
        ))}
      </dl>
    </details>
  )
}
