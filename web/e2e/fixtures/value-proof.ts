// "Has this worked?" for tests and the mock API. EVERY NUMBER HERE IS INVENTED: these are not results of the rules, and
// must never be quoted as such. Only the wording is the server's (api/internal/value/proof.go and replay.go).
import type { IdeaProof, PickLine, PickScore } from '../../src/lib/value'

export const score = (over: Partial<PickScore> = {}): PickScore => ({
  n: 0, beat: 0, medianPct: null, medianRange: null, averagePct: null, averageRange: null, stretches: 0, status: 'too_few', text: 'Not enough to say: no 1-month result yet.', ...over,
})
export const line = (months: number, over: Partial<PickLine> = {}): PickLine => ({ months, n: 0, gone: 0, medianPct: null, index: score(), list: score(), noDividend: 0, noIndex: 0, ...over })
export const luck = (against: string) => `Not enough to say. Against ${against}, the range has both better and worse in it, so this can be luck.`
export const HOME = 'their home indexes'
export const LIST = 'the rest of the list'

const few = 'Not enough to say: 4 results from 1 separate 1-month stretch. It takes 30 from 5.'
const all = (months: number, n: number, stretches: number, at: number): PickLine =>
  line(months, {
    n, gone: months === 12 ? 1 : 0, medianPct: at + 1.4, noDividend: 0, noIndex: 3,
    index: score({ n: n - 3, beat: Math.round(n * 0.46), medianPct: -at / 2, medianRange: [-at * 2, at], averagePct: 0.6, averageRange: [-at, at * 1.5], stretches, status: 'unclear', text: luck(HOME) }),
    list: score({ n, beat: Math.round(n * 0.52), medianPct: at / 4, medianRange: [-at, at * 1.6], averagePct: 0.3, averageRange: [-at * 1.2, at * 1.7], stretches, status: 'unclear', text: luck(LIST) }),
  })

export const proof: IdeaProof = {
  rule: 'Nothing is claimed until there are 30 picks from 5 separate stretches of time, each as long as the period measured, and the whole 90% range of both the typical and the average pick lies on one side of zero. The periods, the 6-month headline and this rule were set before there was any result.',
  forward: {
    since: '2026-11-16', count: 6, status: 'too_few', text: 'Not enough to say: no 6-month result yet.',
    lines: [
      line(1, {
        n: 4, medianPct: 1.8, noIndex: 1,
        index: score({ n: 3, beat: 1, medianPct: -0.7, averagePct: -1.1, stretches: 1, text: few.replace('4 results', '3 results') }),
        list: score({ n: 4, beat: 2, medianPct: 0.4, averagePct: -0.2, stretches: 1, text: few }),
      }),
      line(3), line(6), line(12),
    ],
    picks: [
      { symbol: 'PFE', name: 'Pfizer', fit: 'fits', pickedOn: '2026-12-24', price: 24.1, currency: 'USD', to: '', changePct: null, indexPct: null, index: 'S&P 500', gone: false },
      { symbol: 'META', name: 'Meta', fit: 'fits_warnings', pickedOn: '2026-12-14', price: 98.2, currency: 'USD', to: '2026-12-23', changePct: -4.6, indexPct: 0.8, index: 'S&P 500', gone: false },
      { symbol: 'MRNA', name: 'Moderna', fit: 'fits_warnings', pickedOn: '2026-11-16', price: 31.5, currency: 'USD', to: '2026-12-02', changePct: -38.2, indexPct: 1.1, index: 'S&P 500', gone: true },
      { symbol: 'MAYBANK', name: 'Maybank', fit: 'fits', pickedOn: '2026-11-16', price: 9.84, currency: 'MYR', to: '2026-12-23', changePct: 2.7, indexPct: null, index: '', gone: false },
    ],
  },
  past: {
    state: 'done', read: 794, of: 794, finishedAt: '2026-12-24T06:10:00Z', from: '2021-12-31', to: '2026-10-31', dates: 59, companies: 611, judged: 18240, thin: 9120, dated: 2210,
    picks: 118, unread: 12, status: 'unclear', text: luck(LIST),
    lines: [all(1, 116, 41, 1.6), all(3, 110, 18, 3.2), all(6, 97, 9, 5.8), all(12, 71, 5, 9.4)],
    biases: [
      { text: 'Only companies that still exist today are tested. Those that went bankrupt or were taken off the market are missing, and a cheap stock in trouble is exactly the kind that does. How many are missing is unknown.', leans: 'flatters' },
      { text: "The list of companies is today's. Many are on it because they grew large or popular since. That lifts the picks and the rest of the list alike, so it distorts the comparison with an index most.", leans: 'flatters' },
      { text: 'The rules were written in December 2026 by someone who knew how these years went.', leans: 'flatters' },
      { text: 'Yahoo Finance shows accounts as they stand today. Where a company corrected its figures later, the test may see the corrected ones early.', leans: 'either' },
      { text: 'When accounts were published is known for 2,210 of the 18,240 checks. For the rest a late date is assumed, so the test learns of results later than you would have.', leans: 'harms' },
      { text: 'No fees, funding, tax or price slippage.', leans: 'flatters' },
    ],
  },
  verdicts: {
    rule: 'A fall counts as temporary if, 6 or 12 months later, the stock had won back at least half of what it had lost from its 52-week high when the verdict was given. Otherwise it was lasting.',
    count: 9, waiting: 5, other: 1,
    lines: [
      { months: 6, temporary: { n: 2, recovered: 1 }, lasting: { n: 1, recovered: 0 }, differencePct: 50, range: null, stretches: 1, status: 'too_few', text: 'Not enough to say: 3 scored verdicts so far. It takes 30, at least 10 of each kind, from 5 separate 6-month stretches.' },
      { months: 12, temporary: { n: 0, recovered: 0 }, lasting: { n: 0, recovered: 0 }, differencePct: null, range: null, stretches: 0, status: 'too_few', text: '' },
    ],
  },
}
