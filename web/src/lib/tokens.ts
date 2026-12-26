// Access tokens: the client of the contract's "Access tokens" and the words the Account page uses for them.
import { API_URL, request } from './api'

export type TokenScope = 'read' | 'paper'
export type AccessToken = {
  id: string
  name: string
  scope: TokenScope
  hint: string // its last four characters
  createdAt: string
  expiresAt: string
  lastUsedAt: string | null
  expired: boolean
}
export type NewToken = { name: string; scope: TokenScope; days: number }

const BASE = '/api/me/tokens'
export const tokensApi = {
  list: (signal?: AbortSignal) => request<{ tokens: AccessToken[]; max: number }>('GET', BASE, undefined, signal),
  /** `secret` is the token itself, in this answer only. */
  create: (body: NewToken) => request<{ token: AccessToken; secret: string }>('POST', BASE, body),
  remove: (id: string) => request<void>('DELETE', `${BASE}/${encodeURIComponent(id)}`),
}

export const SCOPES: Record<TokenScope, { label: string; about: string }> = {
  read: { label: 'Read only', about: 'It can look at your positions, rules, journal and the markets, and change nothing.' },
  paper: { label: 'Read and paper trading', about: "It can also place and close paper trades, add alerts and write journal notes. It still can't touch a real account." },
}

/** Where a program connects. */
export const connectAddress = () => `${API_URL || window.location.origin}/mcp`
