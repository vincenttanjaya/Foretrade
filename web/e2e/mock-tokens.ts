// Access tokens in the mock API (contract "Access tokens"), kept per session. The mock has no /mcp: a token opens nothing.
import { randomBytes, randomUUID } from 'node:crypto'
import type { AccessToken, NewToken } from '../src/lib/tokens'
import type { State } from './mock-api'

type Request = { s: State; id: string; body: unknown }
type Register = (method: string, path: string, handler: (r: Request) => unknown, status?: number) => void
type Fail = new (status: number, code: string, message: string) => Error

const MAX = 10
const states = new WeakMap<State, AccessToken[]>()
const tokensOf = (s: State) => states.get(s) ?? []

/** A changed password ends them all. */
export const dropTokens = (s: State) => void states.delete(s)

export function registerTokens(on: Register, Fail: Fail) {
  on('GET', '/api/me/tokens', ({ s }) => ({ tokens: tokensOf(s), max: MAX }))
  on('POST', '/api/me/tokens', ({ s, body }) => {
    const { name, scope, days } = body as NewToken
    if (typeof name !== 'string' || !name.trim() || name.trim().length > 60) throw new Fail(400, 'bad_request', 'Give the token a name of 1 to 60 characters.')
    if (scope !== 'read' && scope !== 'paper') throw new Fail(400, 'bad_request', 'scope must be read or paper.')
    if (tokensOf(s).length >= MAX) throw new Fail(409, 'conflict', `You can keep ${MAX} access tokens. Remove one first.`)
    const secret = `foretrade_${randomBytes(32).toString('base64url')}`
    const now = Date.now()
    const token: AccessToken = {
      id: randomUUID(), name: name.trim(), scope, hint: secret.slice(-4), createdAt: new Date(now).toISOString(),
      expiresAt: new Date(now + (days ?? 90) * 86_400_000).toISOString(), lastUsedAt: null, expired: false,
    }
    states.set(s, [token, ...tokensOf(s)])
    return { token, secret }
  })
  on('DELETE', '/api/me/tokens/:id', ({ s, id }) => {
    const left = tokensOf(s).filter((t) => t.id !== id)
    if (left.length === tokensOf(s).length) throw new Fail(404, 'not_found', 'Not found.')
    states.set(s, left)
  }, 204)
}
