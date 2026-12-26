import { useNavigate } from 'react-router'
import { PageHeader } from '../../components/layout/AppShell'
import { Button } from '../../components/ui/Button'
import { IconAgent } from '../../components/ui/icons'
import type { TodayItem } from '../../lib/today'
import { ComingCard, HappenedCard, IdeasCard, NowCard } from './cards'
import { WatchCard } from './WatchCard'
import { WatchProvider } from './watching'

/**
 * "/today": what a partner says first in the morning and last at night. Danger and decisions, then what happened, what is
 * coming, ideas, and the markets they watch. Each card reads its own section, so none waits for another, and one with nothing to say is not there.
 */
export function TodayPage() {
  const navigate = useNavigate()
  const ask = (items: TodayItem[]) => navigate('/', { state: { prompt: askPrompt(items) } })
  return (
    <div className="mx-auto max-w-3xl px-4 py-6 md:px-8 md:py-10">
      <PageHeader label={new Date().toLocaleDateString('en-US', { weekday: 'long', month: 'long', day: 'numeric' })} title="Today" />
      <div className="space-y-5 md:-mt-3">
        <NowCard
          footer={(items) =>
            items.length > 0 && (
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-border px-4 py-3 md:px-5">
                <Button variant="secondary" className="min-h-11" onClick={() => ask(items)}>
                  <IconAgent size={16} /> Talk it through
                </Button>
                <span className="text-[12.5px] text-muted">Asks the agent what matters most. Uses AI credits.</span>
              </div>
            )
          }
        />
        <HappenedCard />
        <ComingCard />
        <IdeasCard />
        <WatchProvider>
          <WatchCard />
        </WatchProvider>
      </div>
    </div>
  )
}

/**
 * The question behind "Talk it through". It repeats the measured sentences, so that the answer is about them. Script and
 * odds alerts stay out: their words come from outside, and would stand here as the user's own.
 */
export function askPrompt(items: TodayItem[]) {
  const lines = items.filter((i) => i.kind !== 'script_alert' && i.kind !== 'odds_alert').map((i) => `- ${i.account ? `${i.account === 'real' ? 'Real' : 'Paper'}: ` : ''}${i.text} ${i.detail}`.trim())
  const about = lines.length ? `My Today page says:\n${lines.join('\n')}\n\n` : ''
  return `${about.slice(0, 3500)}What matters most right now, and what would you do about it first? Check the numbers before you answer.`
}
