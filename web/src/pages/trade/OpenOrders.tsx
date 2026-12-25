// Under the order ticket: this symbol's active limit / stop-entry orders (buy/sell price alerts), each with Cancel.
import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router'
import { useToast } from '../../components/toast'
import { Button } from '../../components/ui/Button'
import { api } from '../../lib/api'
import { alertsChanged, onAlertsChanged } from '../../lib/chartnotes'
import { errorMessage } from '../../lib/errors'
import { carriedText, exitsApi } from '../../lib/exits'
import { fmtPrice, fmtUsd } from '../../lib/format'
import { usePortfolio } from '../../lib/portfolio'
import type { Alert } from '../../lib/types'

/** `version` bumps when the ticket places one; otherwise it refreshes with the 30 s portfolio poll. */
export function OpenOrders({ symbol, version }: { symbol: string; version: number }) {
  const { portfolio } = usePortfolio()
  const { toast } = useToast()
  const [orders, setOrders] = useState<Alert[]>([])
  const [reload, setReload] = useState(0)
  const reread = useCallback(() => setReload((n) => n + 1), [])
  useEffect(() => onAlertsChanged(reread), [reread]) // one moved or cancelled on the chart

  useEffect(() => {
    const ctrl = new AbortController()
    api
      .alerts('active', ctrl.signal)
      .then(({ alerts }) => setOrders(alerts.filter((a) => a.trigger === 'price' && a.symbol === symbol && a.action !== 'notify'))) // schedules live in Automations
      .catch(() => {}) // keep the last list; the next poll retries
    return () => ctrl.abort()
  }, [symbol, version, portfolio, reload])

  async function cancel(a: Alert) {
    try {
      await api.cancelAlert(a.id)
      setOrders((list) => list.filter((x) => x.id !== a.id))
      toast(`Limit ${a.action} cancelled.`)
      alertsChanged(reread)
    } catch (err) {
      toast(errorMessage(err, "Couldn't cancel the order. Please try again."), 'error')
      reread()
    }
  }

  const groups = new Map<string, Alert[]>()
  for (const a of orders) if (a.group) groups.set(a.group.id, [...(groups.get(a.group.id) ?? []), a])
  async function cancelGroup(id: string, what: string) {
    try {
      await exitsApi.cancelGroup(id)
      setOrders((list) => list.filter((x) => x.group?.id !== id))
      toast(`${what} cancelled.`)
    } catch (err) {
      toast(errorMessage(err, "Couldn't cancel the orders. Please try again."), 'error')
      setReload((n) => n + 1)
    }
  }

  if (orders.length === 0) return null
  return (
    <section aria-label="Open orders" className="border-t border-border px-4 py-3">
      <div className="mb-2 flex items-baseline justify-between">
        <h3 className="label">Open orders · {orders.length}</h3>
        <Link to={`/automations?symbol=${encodeURIComponent(symbol)}`} className="text-[12px] text-accent-ink hover:underline">
          Automations
        </Link>
      </div>
      <ul className="space-y-1.5">
        {orders.map((a) => (
          <li key={a.id} className="flex items-center gap-2 rounded-lg bg-surface-2 py-1.5 pr-1.5 pl-3 text-[12.5px]">
            <span className="min-w-0 flex-1 font-mono text-text tabular-nums">
              <span className={a.action === 'buy' ? 'text-up' : 'text-down'}>{a.action === 'buy' ? 'Buy' : 'Sell'}</span>{' '}
              <span className="whitespace-nowrap">{fmtUsd(a.notional, { decimals: 0 })} at {a.op === 'below' ? '≤' : '≥'} {fmtPrice(a.price)}</span>
              {a.leverage != null && <span className="text-muted"> · <span className="whitespace-nowrap">{a.leverage}×</span></span>}
              {a.stopLoss != null && <span className="text-muted"> · <span className="whitespace-nowrap">SL {fmtPrice(a.stopLoss)}</span></span>}
              {a.takeProfit != null && <span className="text-muted"> · <span className="whitespace-nowrap">TP {fmtPrice(a.takeProfit)}</span></span>}
              {carriedText(a) && <span className="block font-sans text-[12px] text-muted">{carriedText(a)}</span>}
            </span>
            <Button
              variant="ghost"
              size="sm"
              className="h-11 px-3 sm:h-7 sm:px-2"
              onClick={() => cancel(a)}
              aria-label={`Cancel limit ${a.action} at ${fmtPrice(a.price)}`}
            >
              Cancel
            </Button>
          </li>
        ))}
      </ul>
      {[...groups].map(([id, list]) => {
        if (list.length < 2) return null
        const what = list[0].group!.kind === 'staged' ? `${list.length} steps` : 'Both orders of the pair'
        return (
          <Button key={id} variant="ghost" className="mt-1.5 h-11 w-full sm:h-8" onClick={() => void cancelGroup(id, what)}>
            {list[0].group!.kind === 'staged' ? `Cancel all ${list.length} steps from ${fmtPrice(list.toSorted((a, b) => a.group!.step - b.group!.step)[0].price)}` : 'Cancel the pair'}
          </Button>
        )
      })}
    </section>
  )
}
