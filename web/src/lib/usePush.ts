import { useEffect } from 'react'
import { useNavigate } from 'react-router'
import { useAuth } from './auth'
import { syncDevice } from './push'

/** In the app: keeps this device subscribed and opens the page a notification points to. */
export function usePush() {
  const navigate = useNavigate()
  const userId = useAuth().user?.id
  useEffect(() => {
    if (userId) syncDevice(userId).catch(() => {}) // tried again when the app next opens
  }, [userId])
  useEffect(() => {
    const worker = navigator.serviceWorker
    if (!worker) return
    const opened = (e: MessageEvent) => {
      const m = e.data as { type?: string; url?: string } | null
      if (m?.type !== 'open' || !/^\/(?!\/)/.test(m.url ?? '')) return
      e.ports[0]?.postMessage('ok')
      navigate(m.url!)
    }
    worker.addEventListener('message', opened)
    return () => worker.removeEventListener('message', opened)
  }, [navigate])
}
