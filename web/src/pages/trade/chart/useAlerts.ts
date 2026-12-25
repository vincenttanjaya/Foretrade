import { useEffect, useState } from 'react'
import { api } from '../../../lib/api'
import { onAlertsChanged } from '../../../lib/chartnotes'
import { usePortfolio } from '../../../lib/portfolio'
import type { Alert } from '../../../lib/types'

/** The user's active price alerts and limit orders on `symbol`, read again with the 30 s portfolio poll and on a change. */
export function useSymbolAlerts(symbol: string) {
  const { portfolio } = usePortfolio()
  const [read, setRead] = useState<{ symbol: string; alerts: Alert[] }>({ symbol, alerts: [] })
  const [reload, setReload] = useState(0)
  useEffect(() => onAlertsChanged(() => setReload((n) => n + 1)), [])
  useEffect(() => {
    const ctrl = new AbortController()
    api.alerts('active', ctrl.signal).then(
      ({ alerts }) => setRead({ symbol, alerts: alerts.filter((a) => a.trigger === 'price' && a.symbol === symbol && a.price != null) }),
      () => {}, // keep the last list; the next poll retries
    )
    return () => ctrl.abort()
  }, [symbol, portfolio, reload])
  return read.symbol === symbol ? read.alerts : []
}
