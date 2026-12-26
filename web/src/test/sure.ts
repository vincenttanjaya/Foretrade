// The journal's "how sure you were" the way the API measures it (journal/sure.go), for the page tests and the mock.
import type { JournalTrade } from '../lib/journal'
import type { Calibration, SureLevel, SureRow } from '../lib/sure'
import { winRange } from './journal'

// Not lib/sure's own list: the mock runs in Node, where the API client it comes with can't load.
export const LEVELS: SureLevel[] = [90, 80, 70, 60, 50, 40, 30]

export function sureRow(said: number, worked: number, n: number): SureRow {
  const rate = winRange(worked, n)
  const [low, high] = [rate.low!, rate.high!]
  const verdict = n < 10 ? 'early' : high < said ? 'over' : low > said ? 'under' : low >= said - 15 && high <= said + 15 ? 'fits' : 'unclear'
  return { said, trades: n, worked, rate, verdict }
}

const DETAIL: Record<SureRow['verdict'], string> = {
  over: 'That is less often than you said, by more than chance would explain.', under: 'That is more often than you said, by more than chance would explain.', fits: 'That is close to what you said.',
  early: 'That is too few trades to say anything about: it takes 10 at one level.', unclear: 'The range is still too wide to say whether you are off.',
}

export function calibrationOf(trades: JournalTrade[]): Calibration {
  const said = trades.filter((t) => t.sure)
  const closed = said.filter((t) => t.status === 'closed')
  const out: Calibration = {
    trades: closed.length, need: 20, open: said.filter((t) => t.status === 'open').length, noResult: said.filter((t) => t.status === 'reset' || t.status === 'partial').length,
    costsMissing: closed.filter((t) => t.feesMissing || t.fundingMissing).length, headline: '', detail: '', all: null, levels: [], score: null,
  }
  if (closed.length < 20) return out
  const won = (ts: JournalTrade[]) => ts.filter((t) => t.pnl > 0).length
  const levels = LEVELS.flatMap((p) => {
    const ts = closed.filter((t) => t.sure!.pct === p)
    return ts.length ? [sureRow(p, won(ts), ts.length)] : []
  })
  const share = won(closed) / closed.length
  const off = (r: SureRow) => Number(r.verdict === 'over' || r.verdict === 'under')
  const top = levels.toSorted((a, b) => off(b) - off(a) || b.trades - a.trades)[0]
  const brier = (p: (t: JournalTrade) => number) => closed.reduce((a, t) => a + (p(t) - Number(t.pnl > 0)) ** 2, 0) / closed.length
  return {
    ...out, levels, headline: `When you said ${top.said}%, it worked ${Math.round(top.rate.value)}% of the time (${top.worked} of ${top.trades}).`, detail: DETAIL[top.verdict],
    all: sureRow(closed.reduce((a, t) => a + t.sure!.pct, 0) / closed.length, won(closed), closed.length),
    score: { brier: brier((t) => t.sure!.pct / 100), average: brier(() => share), averagePct: share * 100, verdict: closed.length < 50 ? 'too_few' : 'no_edge', need: 50 },
  }
}
