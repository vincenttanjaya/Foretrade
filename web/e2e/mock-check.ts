// "Could this be luck?" for the mock API (contract "POST /api/strategies/check"): one stored answer, about the run it was asked for.
import type { StrategyCheck } from '../src/lib/check'
import { strategyCheck } from '../src/test/check'

type On<S> = (method: string, path: string, handler: (c: { s: S; q: URLSearchParams; id: string; body: any }) => unknown, status?: number) => void

export function registerCheck<S>(on: On<S>, refuse: (message: string) => Error) {
  on('POST', '/api/strategies/check', ({ body }): { check: StrategyCheck } => {
    if (!body.spec) throw refuse('spec is required.')
    const leverage = body.perp?.leverage ?? 0
    return { check: strategyCheck({ leverage, ...(body.endT ? { endT: body.endT } : {}) }) }
  })
}
