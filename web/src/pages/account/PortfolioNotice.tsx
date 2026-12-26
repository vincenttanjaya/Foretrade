import { Button } from '../../components/ui/Button'
import { cx } from '../../lib/cx'
import { usePortfolio } from '../../lib/portfolio'

/**
 * Why the paper account is empty or old: placeholders that never fill, or yesterday's worth beside today's date, don't say
 * that something is wrong. One missed read beside fresh numbers is not worth a word.
 */
export function PortfolioNotice({ className }: { className?: string }) {
  const { portfolio, readAt, misses, refresh } = usePortfolio()
  if (misses < (portfolio ? 2 : 1)) return null
  return (
    <div role="status" className={cx('flex flex-wrap items-center gap-x-4 gap-y-2 rounded-[14px] border border-accent/50 bg-accent-soft px-4 py-3 text-[13px] leading-relaxed text-text', className)}>
      <p className="min-w-0 flex-1 basis-60">
        {portfolio && readAt
          ? `Couldn't refresh. These numbers are from ${new Date(readAt).toLocaleTimeString('en-US', { hour: 'numeric', minute: '2-digit' })}, and stops may not be watched.`
          : "Your paper account can't be read right now, most likely because its prices can't. Nothing in it is lost."}{' '}
        Trying again by itself.
      </p>
      <Button size="sm" variant="secondary" onClick={() => void refresh()}>Try now</Button>
    </div>
  )
}
