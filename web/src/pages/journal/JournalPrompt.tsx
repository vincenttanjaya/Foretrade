import { useEffect, useEffectEvent, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router'
import { Button } from '../../components/ui/Button'
import { IconX } from '../../components/ui/icons'
import { PriceChange } from '../../components/ui/PriceChange'
import { cx } from '../../lib/cx'
import { FEELINGS, journal, RATINGS, type JournalTrade } from '../../lib/journal'
import { usePortfolio } from '../../lib/portfolio'
import type { Portfolio } from '../../lib/types'
import { useNoteSaver } from './NoteForm'
import { AccountBadge, Chips, TOUCH } from './parts'

const AFTER_TOAST = 4_500 // ms: the order's own message is read first, in the same corner
// Pages whose own buttons are where the card would lie on a phone: a round of practice, the message box, a form. It waits.
const BUSY = /^\/($|chat\/|practice|hold|forecasts\/new|account\/rules)/
const held = (p: Portfolio) => p.positions.map((x) => `${x.symbol}:${Math.sign(x.qty)}`)

/**
 * Three taps after a trade closes: why, how it felt, was it a good decision. It never blocks the page, asks about one
 * trade once, and stays away when the journal can't be reached.
 */
export function JournalPrompt() {
  const { portfolio } = usePortfolio()
  const { pathname } = useLocation()
  const [ask, setAsk] = useState<{ trade: JournalTrade; setups: string[] } | null>(null)
  const before = useRef<string[] | null>(null)
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)

  const look = useEffectEvent(() => {
    journal.prompt().then(
      ({ trade, setups }) => setAsk(trade && { trade, setups }),
      () => {}, // a question nobody asked for must not turn into an error message
    )
  })
  useEffect(() => {
    if (!portfolio) return
    const now = held(portfolio)
    const was = before.current
    before.current = now
    if (was && was.every((p) => now.includes(p))) return
    clearTimeout(timer.current)
    timer.current = setTimeout(look, was ? AFTER_TOAST : 0)
  }, [portfolio])
  useEffect(() => () => clearTimeout(timer.current), [])

  if (!ask || BUSY.test(pathname) || pathname === `/journal/trades/${ask.trade.id}`) return null
  return <Questions key={ask.trade.id} {...ask} raised={pathname.startsWith('/trade/')} close={() => setAsk(null)} />
}

type Step = 'setup' | 'feeling' | 'rating'
const ASK: Record<Step, { title: string; label: string }> = {
  setup: { title: 'Why did you take it?', label: 'Setup' },
  feeling: { title: 'How did you feel?', label: 'Feeling' },
  rating: { title: 'Was it a good decision, whatever the result?', label: 'Rating of the decision' },
}

/** One question at a time, so the card stays small on a phone; each tap is saved and brings the next one. */
function Questions({ trade: t, setups, raised, close }: { trade: JournalTrade; setups: string[]; raised: boolean; close: () => void }) {
  const steps = (['setup', 'feeling', 'rating'] as const).filter((s) => s !== 'setup' || (setups.length > 0 && !t.note?.setup))
  const [at, setAt] = useState(0)
  const [answered, setAnswered] = useState(false) // the API doesn't ask again about a trade with a feeling or a rating
  const { save, retry, state } = useNoteSaver(t.id, () => {})
  const [failed, setFailed] = useState(false)
  const question = useRef<HTMLHeadingElement>(null)
  const step = steps[at]
  const items = step === 'setup' ? setups.map((s) => [s, s] as const) : step === 'feeling' ? FEELINGS : RATINGS
  const next = () => {
    if (at === steps.length - 1 && !answered) leave()
    else setAt(at + 1)
  }
  const pick = (value: string) => {
    save({ [step]: value })
    if (step !== 'setup') setAnswered(true)
    setAt(at + 1)
  }
  useEffect(() => { if (at) question.current?.focus() }, [at]) // the tapped answer is gone: a keyboard goes on from here
  const done = !step && state === 'saved'
  useEffect(() => {
    if (!done) return
    const t = setTimeout(close, 1_800)
    return () => clearTimeout(t)
  }, [done])

  const leave = () => {
    if (!answered) journal.note(t.id, { skipped: true }).catch(() => {}) // asked again next time at worst
    close()
  }
  const never = async () => {
    try {
      const { settings } = await journal.settings()
      await journal.saveSettings({ ...settings, prompt: false })
      close()
    } catch {
      setFailed(true)
    }
  }
  return (
    <aside
      aria-label="Note on the trade you just closed"
      className={cx(
        'card fixed inset-x-3 z-40 max-h-[60dvh] animate-fade-up overflow-y-auto p-4 shadow-[0_16px_40px_-12px_rgb(15_27_45/0.35)] md:inset-x-auto md:right-6 md:bottom-6 md:w-[400px] print:hidden',
        raised ? 'bottom-[calc(134px+env(safe-area-inset-bottom))]' : 'bottom-[calc(68px+env(safe-area-inset-bottom))]', // the trade page has a bar of its own above the phone's navigation
      )}
    >
      <div className="flex items-start justify-between gap-2">
        <div className="min-w-0">
          <h2 className="text-[15px] font-medium text-text">How was that {t.symbol} trade?</h2>
          <p className="mt-0.5 flex flex-wrap items-center gap-2 text-[13px]"><AccountBadge account={t.account} venue={t.venue} /> <PriceChange value={t.pnl} kind="usd" /></p>
        </div>
        <button type="button" aria-label="Not now" onClick={leave} className="-mt-1.5 -mr-1.5 grid size-11 shrink-0 place-items-center rounded-lg text-muted hover:bg-surface-2 hover:text-text"><IconX size={18} /></button>
      </div>
      <h3 ref={question} tabIndex={-1} aria-live="polite" className="mt-3.5 mb-2.5 flex items-baseline justify-between gap-3 text-[13.5px] text-text outline-none">
        {step ? ASK[step].title : done ? 'Saved in your journal.' : state === 'failed' ? 'Not saved yet.' : 'Saving…'}
        {step && <span className="shrink-0 text-[12px] text-muted">{at + 1} of {steps.length}</span>}
      </h3>
      {step && <Chips key={step} label={ASK[step].label} items={items} value="" onChange={(v) => pick(v as string)} />}
      {(state === 'failed' || failed) && (
        <p role="alert" className="mt-2 text-[12.5px] text-down">
          That could not be saved. {state === 'failed' && <button type="button" className="min-h-11 px-1 underline" onClick={() => void retry()}>Try again</button>}
        </p>
      )}
      <div className="mt-2 flex flex-wrap items-center justify-between gap-x-3">
        <Link to={`/journal/trades/${encodeURIComponent(t.id)}`} onClick={close} className="inline-flex min-h-11 items-center text-[13px] font-medium text-accent-ink hover:underline">Write more</Link>
        {step && (
          <span className="flex">
            <Button variant="ghost" size="sm" className={TOUCH} onClick={next}>Skip</Button>
            <Button variant="ghost" size="sm" className={TOUCH} onClick={never}>Don't ask again</Button>
          </span>
        )}
      </div>
    </aside>
  )
}
