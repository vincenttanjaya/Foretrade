// The mock API's Today page (contract "Today"): a busy day, or the one a test asked for with POST /__e2e/today-fixture.
import { quietSections, todaySections } from '../src/test/today'
import type { TodayKey } from '../src/lib/today'

type Ctx = { s: object; body: any; id: string }
type On = (method: string, path: string, handler: (c: Ctx) => unknown, status?: number) => unknown
type Failure = new (status: number, code: string, msg: string) => Error

export function registerToday(on: On, Fail: Failure) {
  const scenario = new WeakMap<object, 'busy' | 'quiet' | 'partial'>()
  on('POST', '/__e2e/today-fixture', ({ s, body }) => {
    scenario.set(s, body.scenario)
    return {}
  })
  const sections = (s: object) => {
    const kind = scenario.get(s) ?? 'busy'
    const all = kind === 'busy' ? todaySections() : quietSections()
    if (kind === 'partial') all.now = { ...all.now, skipped: ['your real positions'], checked: [], notes: [] }
    return all
  }
  on('GET', '/api/today', ({ s }) => ({ sections: Object.values(sections(s)) }))
  on('GET', '/api/today/:id', ({ s, id }) => {
    const section = sections(s)[id as TodayKey]
    if (!section) throw new Fail(404, 'not_found', 'Not found.')
    return { section }
  })
}
