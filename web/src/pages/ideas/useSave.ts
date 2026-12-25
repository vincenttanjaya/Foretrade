import { useState } from 'react'
import { useToast } from '../../components/toast'
import { errorMessage } from '../../lib/errors'
import { valueApi, type IdeaSave } from '../../lib/value'

/** Saves or removes one stock; `onChange` gets the save (null once removed) after the server agreed. */
export function useSave(onChange: (symbol: string, saved: IdeaSave | null) => void) {
  const { toast } = useToast()
  const [busy, setBusy] = useState<string | null>(null)
  async function toggle(symbol: string, saved: boolean) {
    setBusy(symbol)
    try {
      if (saved) {
        await valueApi.unsave(symbol)
        onChange(symbol, null)
      } else onChange(symbol, await valueApi.save(symbol))
    } catch (err) {
      toast(errorMessage(err, saved ? "Couldn't remove it." : "Couldn't save it."), 'error')
    } finally {
      setBusy(null)
    }
  }
  return { busy, toggle }
}
