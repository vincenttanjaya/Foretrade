import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { PageHeader } from '../../components/layout/AppShell'
import { buttonClass } from '../../components/ui/Button'
import { Card, CardHeader } from '../../components/ui/Card'
import { IconCheck, IconInfo, IconX } from '../../components/ui/icons'
import { LineChart } from '../../components/ui/LineChart'
import { Stat } from '../../components/ui/Stat'
import { cx } from '../../lib/cx'
import { fmtDate, fmtPct, fmtUsd } from '../../lib/format'
import { barDate, barWord, FILL_WORDS, fmtPx, type Check, type Round } from '../../lib/practice'
import { PracticeChart } from './PracticeChart'

const pct = (n: number) => fmtPct(n, { sign: true, decimals: 1 })
const tone = (n: number) => (n > 0.049 ? 'up' : n < -0.049 ? 'down' : 'neutral')
export const day = (iso: string) => fmtDate(`${iso}T12:00:00Z`)

/** The result against holding and against no leverage, in a sentence. */
export function verdict(r: Round): string {
  const x = r.result!
  if (!x.trades.length) return `You did not trade. Holding it without leverage came to ${pct(x.holdPct)}.`
  const than = (other: number) => (Math.abs(x.returnPct - other) < 0.05 ? 'the same as' : x.returnPct > other ? 'better than' : 'worse than')
  const mine = x.returnPct < -0.049 ? `You lost ${fmtPct(-x.returnPct, { decimals: 1 })}` : `You made ${pct(x.returnPct)}`
  return `${mine}: ${than(x.holdPct)} holding it without leverage (${pct(x.holdPct)}), and ${than(x.onePct)} your own trades at 1× (${pct(x.onePct)}).`
}

/** Account values by bar as dated points. Bars of one day are spread over it, so their order shows. */
export function dated(r: Round, values: number[]) {
  let same = 0
  return values.map((v, i) => {
    const b = r.candles[r.start + i]
    same = i && r.candles[r.start + i - 1].day === b.day ? same + 1 : 0
    return { t: Date.parse(barDate(r.reveal!.from, b.day)) / 1000 + same * 3600, v }
  })
}

/** A finished round: what it was, how it went, whether the plan held. */
export function Score({ round: r }: { round: Round }) {
  const x = r.result!
  const what = r.reveal!
  return (
    <div>
      <PageHeader
        label="Practice · it was"
        title={
          <>
            {what.name} <span className="font-mono text-[0.6em] text-muted">{what.symbol}</span>
          </>
        }
        subtitle={
          <>
            {what.from ? `${day(what.from)} to ${day(what.to)}` : `${r.bar} bars`}, {barWord(r.barSize)} bars. {what.source}.
          </>
        }
        actions={
          <>
            {what.tradable && (
              <Link to={`/trade/${encodeURIComponent(what.symbol)}`} className={buttonClass('secondary')}>
                Its chart today
              </Link>
            )}
            <Link to="/practice" className={buttonClass('primary')}>
              New round
            </Link>
          </>
        }
      />

      <Card className="p-5">
        <p className="text-[16px] leading-relaxed text-pretty">{verdict(r)}</p>
        <div className="mt-5 grid grid-cols-2 gap-x-6 gap-y-5 md:grid-cols-4">
          <Stat label="Your result" value={pct(x.returnPct)} tone={tone(x.returnPct)} sub={`${fmtUsd(x.endUsd, { decimals: 0 })} of ${fmtUsd(r.startUsd, { decimals: 0 })}`} />
          <Stat label="Holding, 1×" value={pct(x.holdPct)} tone={tone(x.holdPct)} sub={`worst drop ${fmtPct(-x.holdWorstPct || 0, { decimals: 1 })}`} />
          <Stat label="Your trades at 1×" value={x.trades.length ? pct(x.onePct) : '—'} tone={tone(x.onePct)} sub={x.trades.length ? `worst drop ${fmtPct(-x.oneWorstPct || 0, { decimals: 1 })}` : 'no trades'} />
          <Stat label="Your worst drop" value={fmtPct(-x.worstPct || 0, { decimals: 1 })} sub={x.liquidations ? `${x.liquidations === 1 ? 'liquidated once' : `liquidated ${x.liquidations} times`}` : 'from the highest point'} tone={x.liquidations ? 'down' : 'neutral'} />
        </div>
        <p className="mt-4 text-[13px] text-muted">
          Fees {fmtUsd(x.fees)}, funding {fmtUsd(x.funding, { sign: true })} (an estimate), both counted.
          {x.early && ` You ended after ${r.bar} of ${r.bars} bars, so holding is measured to there too.`}
          {what.ownListed
            ? ` Played at up to ${r.terms.maxLeverage}×; ${r.terms.venue} allows ${what.ownLeverage}× on ${what.symbol}.`
            : ` ${r.terms.venue} lists no contract on ${what.symbol}; its terms for large stocks stood in.`}
        </p>
      </Card>

      <div className="mt-4 grid gap-4 lg:grid-cols-[minmax(0,1fr)_340px] lg:items-start">
        <Card className="min-w-0 overflow-hidden pt-2">
          {r.candles.length > 0 ? (
            <>
              <PracticeChart round={r} />
              {r.start + r.bar < r.candles.length - 1 && <p className="px-5 pb-4 text-[13px] text-muted">The faint bars are what came after you ended the round.</p>}
            </>
          ) : (
            <p className="px-5 py-10 text-center text-sm text-muted">The chart of a round this old is no longer kept, only its score.</p>
          )}
        </Card>
        <Card>
          <CardHeader title="Discipline" label={x.discipline ? (x.discipline.held ? 'It held' : 'It broke') : 'Nothing to judge'} />
          <div className="px-5 pb-5">
            {x.discipline ? (
              <ul className="space-y-3 text-[14px] leading-relaxed">
                {x.discipline.checks.map((c) => (
                  <CheckLine key={c.key} check={c} />
                ))}
              </ul>
            ) : (
              <p className="text-sm text-muted">There was no trade.</p>
            )}
            {x.discipline?.checks.some((c) => c.key === 'risk' && c.ok == null) && (
              <Link to="/account/rules" className={buttonClass('secondary', 'sm', 'mt-4')}>
                Set a rule
              </Link>
            )}
          </div>
        </Card>
      </div>

      {r.candles.length > 0 && x.curve.length > 2 && (
        <Card className="mt-4 p-5">
          <h2 className="mb-3 font-display text-[19px] font-medium">Your account against holding</h2>
          <LineChart
            height={220}
            minSpan={r.startUsd * 0.02}
            format={(v) => fmtUsd(v, { decimals: 0 })}
            series={[
              { name: 'You', points: dated(r, x.curve) },
              { name: 'Holding at 1×', points: dated(r, x.holdCurve), muted: true },
            ]}
          />
        </Card>
      )}

      {x.trades.length > 0 && (
        <Card className="mt-4">
          <CardHeader title={x.trades.length === 1 ? 'Your trade' : `Your ${x.trades.length} trades`} />
          <ul className="divide-y divide-border border-t border-border">
            {x.trades.map((t, i) => (
              <li key={i} className="flex flex-wrap items-baseline gap-x-4 gap-y-1 px-5 py-3 text-[13.5px]">
                <b className="font-medium">
                  {t.side === 'long' ? 'Long' : 'Short'} {t.leverage}×
                </b>
                <span className="text-muted">
                  bar {t.openBar - r.start} to {t.closeBar - r.start}, {fmtPx(t.entry)} to {fmtPx(t.exit)}
                  {t.adds > 0 && `, added ${t.adds === 1 ? 'once' : `${t.adds} times`}`}
                </span>
                <span className="text-muted">{FILL_WORDS[t.end]}</span>
                <span className={cx('ml-auto font-mono tabular-nums', t.pnl > 0 ? 'text-up' : t.pnl < 0 ? 'text-down' : '')}>
                  {fmtUsd(t.pnl, { sign: true })} ({fmtPct(t.pnlPct, { sign: true, decimals: 1 })})
                </span>
              </li>
            ))}
          </ul>
        </Card>
      )}
      <p className="mt-6 text-[12.5px] text-muted">Practice on past prices. Nothing here touches your paper account, your journal or a real trade. One round says very little about skill.</p>
    </div>
  )
}

function CheckLine({ check: c }: { check: Check }) {
  const [icon, color, word]: [ReactNode, string, string] =
    c.ok == null ? [<IconInfo size={16} />, 'text-muted', 'Not checked: '] : c.ok ? [<IconCheck size={16} />, 'text-up', 'Held: '] : [<IconX size={16} />, 'text-down', 'Broken: ']
  return (
    <li className="flex items-start gap-2.5">
      <span className={cx('mt-1 shrink-0', color)}>{icon}</span>
      <span>
        <span className="sr-only">{word}</span>
        {c.text}
      </span>
    </li>
  )
}
