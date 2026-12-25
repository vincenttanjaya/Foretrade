import { useEffect, useEffectEvent, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router'
import { Button } from '../../components/ui/Button'
import { IconX } from '../../components/ui/icons'
import { PriceChange } from '../../components/ui/PriceChange'
import { FEELINGS, journal, RATINGS, type JournalTrade, type Rating } from '../../lib/journal'
import { usePortfolio } from '../../lib/portfolio'
import type { Portfolio } from '../../lib/types'
import { useNoteSaver } from './NoteForm'
import { AccountBadge, Chips, TOUCH } from './parts'

const AFTER_TOAST = 4_500 // ms: the order's own message is read first, in the same corner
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

  if (!ask || pathname === `/journal/trades/${ask.trade.id}`) return null
  return <Questions key={ask.trade.id} {...ask} close={() => setAsk(null)} />
}

function Questions({ trade: t, setups, close }: { trade: JournalTrade; setups: string[]; close: () => void }) {
  const [picked, setPicked] = useState({ setup: t.note?.setup ?? '', feeling: '', rating: '' as Rating | '' })
  const { save, retry, state } = useNoteSaver(t.id, () => {})
  const [failed, setFailed] = useState(false)
  const pick = (p: Partial<typeof picked>) => {
    setPicked((old) => ({ ...old, ...p }))
    save(p)
  }
  const done = state === 'saved' && !!picked.feeling && !!picked.rating && (!!picked.setup || !setups.length)
  useEffect(() => {
    if (!done) return
    const t = setTimeout(close, 1_400)
    return () => clearTimeout(t)
  }, [done])

  const skip = () => {
    if (!picked.feeling && !picked.rating) journal.note(t.id, { skipped: true }).catch(() => {}) // asked again next time at worst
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
      className="card fixed inset-x-3 bottom-[calc(68px+env(safe-area-inset-bottom))] z-40 max-h-[70dvh] animate-fade-up overflow-y-auto p-4 shadow-[0_16px_40px_-12px_rgb(15_27_45/0.35)] md:inset-x-auto md:right-6 md:bottom-6 md:w-[400px] print:hidden"
    >
      <div className="flex items-start justify-between gap-2">
        <div className="min-w-0">
          <h2 className="text-[15px] font-medium text-text">How was that {t.symbol} trade?</h2>
          <p className="mt-0.5 flex flex-wrap items-center gap-2 text-[13px]"><AccountBadge account={t.account} venue={t.venue} /> <PriceChange value={t.pnl} kind="usd" /></p>
        </div>
        <button type="button" aria-label="Not now" onClick={skip} className="-mt-1.5 -mr-1.5 grid size-11 shrink-0 place-items-center rounded-lg text-muted hover:bg-surface-2 hover:text-text"><IconX size={18} /></button>
      </div>
      {done ? (
        <p role="status" className="py-4 text-sm text-text">Saved in your journal.</p>
      ) : (
        <>
          {setups.length > 0 && <Ask title="Why did you take it?"><Chips label="Setup" items={setups.map((s) => [s, s] as const)} value={picked.setup} onChange={(v) => pick({ setup: v as string })} /></Ask>}
          <Ask title="How did you feel?"><Chips label="Feeling" items={FEELINGS} value={picked.feeling} onChange={(v) => pick({ feeling: v as string })} /></Ask>
          <Ask title="Was it a good decision, whatever the result?"><Chips label="Rating of the decision" items={RATINGS} value={picked.rating} onChange={(v) => pick({ rating: v as Rating | '' })} /></Ask>
          <div className="mt-3 flex flex-wrap items-center justify-between gap-x-3">
            <Link to={`/journal/trades/${encodeURIComponent(t.id)}`} onClick={close} className="inline-flex min-h-11 items-center text-[13px] font-medium text-accent-ink hover:underline">Write more</Link>
            <Button variant="ghost" size="sm" className={TOUCH} onClick={never}>Don't ask again</Button>
          </div>
          {(state === 'failed' || failed) && (
            <p role="alert" className="mt-1 text-[12.5px] text-down">
              That could not be saved. {state === 'failed' && <button type="button" className="min-h-11 underline" onClick={() => void retry()}>Try again</button>}
            </p>
          )}
        </>
      )}
    </aside>
  )
}

const Ask = ({ title, children }: { title: string; children: React.ReactNode }) => (
  <div className="mt-3.5">
    <h3 className="mb-2 text-[13px] text-muted">{title}</h3>
    {children}
  </div>
)
