import { useState } from 'react'
import { useLocation, useNavigate, useParams } from 'react-router'
import { Button } from '../../components/ui/Button'
import { EmptyState } from '../../components/ui/EmptyState'
import { IconAlert } from '../../components/ui/icons'
import { Skeleton } from '../../components/ui/Spinner'
import { useRead } from '../../lib/journal'
import { practice, type Round } from '../../lib/practice'
import { Play } from './Play'
import { Score } from './Score'
import { Start } from './Start'

/** "/practice": trading a hidden stretch of the past bar by bar. "/practice/:id" is one round, usually a finished one. */
export function PracticePage() {
  const { id } = useParams()
  return <div className="mx-auto max-w-6xl px-4 pt-4 pb-6 md:px-8 md:pt-8">{id ? <One key={id} id={id} /> : <Home />}</div>
}

function Home() {
  const navigate = useNavigate()
  const { value, error, reload } = useRead('practice', practice.home, 'Practice could not be loaded.')
  const [round, setRound] = useState<Round | null>(null) // since this page was opened
  const now = round ?? value?.round
  if (now)
    return (
      <Play
        round={now}
        onChange={(r) => (r.status === 'finished' ? void navigate(`/practice/${r.id}`, { state: { round: r } }) : setRound(r))}
      />
    )
  if (error) return <Failed message={error} retry={reload} />
  return value ? <Start stats={value.stats} onStart={setRound} /> : <Waiting />
}

function One({ id }: { id: string }) {
  const navigate = useNavigate()
  const given = (useLocation().state as { round?: Round } | null)?.round
  const [round, setRound] = useState<Round | null>(given?.id === id ? given : null) // the round that just ended is here already
  const { value, error, reload } = useRead(id, (signal) => (round ? Promise.resolve({ round }) : practice.round(id, signal)), 'The round could not be loaded.')
  const now = round ?? value?.round
  if (now) return now.status === 'finished' ? <Score round={now} /> : <Play round={now} onChange={setRound} />
  if (error) return <Failed message={error} retry={reload} back={() => void navigate('/practice')} />
  return <Waiting />
}

function Waiting() {
  return (
    <div role="status" aria-label="Loading practice">
      <Skeleton className="h-9 w-72 max-w-full" />
      <Skeleton className="mt-6 h-80 w-full rounded-[14px]" />
    </div>
  )
}

function Failed({ message, retry, back }: { message: string; retry: () => void; back?: () => void }) {
  return (
    <div className="py-10">
      <h1 className="sr-only">Practice</h1>
      <EmptyState
        icon={<IconAlert size={20} />}
        title="This did not load"
        description={message}
        action={
          <div className="flex gap-2">
            <Button onClick={retry}>Try again</Button>
            {back && (
              <Button variant="secondary" onClick={back}>
                All rounds
              </Button>
            )}
          </div>
        }
      />
    </div>
  )
}
