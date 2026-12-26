import { screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { api, ApiError } from '../../lib/api'
import { connectAddress, tokensApi, type AccessToken } from '../../lib/tokens'
import { renderPage, stubSession } from '../../test/utils'
import { Security } from './Security'

const SECRET = `foretrade_${'k'.repeat(39)}wxyz`
const token = (over: Partial<AccessToken> = {}): AccessToken => ({
  id: 't1', name: 'Old laptop', scope: 'read', hint: 'abcd', createdAt: '2026-10-01T10:00:00Z', expiresAt: '2026-12-30T10:00:00Z', lastUsedAt: null, expired: false, ...over,
})

function open(tokens: AccessToken[] = [], max = 10) {
  const list = stubSession().accessTokens.mockResolvedValue({ tokens, max })
  return { ...renderPage(<Security />), list }
}
const section = () => screen.getByRole('region', { name: 'Access tokens' })

describe('Access tokens', () => {
  it('is what a message about a new token opens', async () => {
    const seen = vi.fn()
    Element.prototype.scrollIntoView = seen
    stubSession().accessTokens.mockResolvedValue({ tokens: [token()], max: 10 })
    renderPage(<Security />, { route: '/account#access-tokens' })
    await screen.findByText('Old laptop')
    await waitFor(() => expect(seen.mock.contexts).toContain(section()))
  })

  it('makes a token, shows it once with where to connect, and forgets it', async () => {
    const create = vi.spyOn(tokensApi, 'create').mockResolvedValue({ token: token({ id: 't2', name: 'My laptop', scope: 'paper', hint: 'wxyz' }), secret: SECRET })
    const { user } = open()
    const make = await screen.findByRole('button', { name: 'Create token' })
    await user.click(make)
    expect(create).not.toHaveBeenCalled()
    expect(within(section()).getByRole('alert')).toHaveTextContent('Give the token a name')

    await user.type(screen.getByLabelText('Name'), ' My laptop ')
    const scope = screen.getByLabelText('What it can do')
    expect(scope).toHaveValue('read') // the narrow one unless the user picks more
    await user.selectOptions(scope, 'paper')
    expect(scope).toHaveAccessibleDescription(/still can't touch a real account/)
    await user.selectOptions(screen.getByLabelText('Ends after'), '30')
    await user.click(make)
    expect(create).toHaveBeenCalledExactlyOnceWith({ name: 'My laptop', scope: 'paper', days: 30 })

    const field = await screen.findByLabelText('Your new token')
    expect(field).toHaveValue(SECRET)
    expect(field).toHaveFocus()
    expect(field).toHaveAccessibleDescription(/shown only this once/)
    await user.click(screen.getByRole('button', { name: 'Copy token' }))
    expect(await navigator.clipboard.readText()).toBe(SECRET)
    expect(screen.getByLabelText('Address to connect to')).toHaveValue(connectAddress())
    await user.click(screen.getByRole('button', { name: 'I have saved it' }))
    expect(screen.queryByDisplayValue(SECRET)).toBeNull()
    expect(within(screen.getByRole('list', { name: 'Your access tokens' })).getByRole('listitem')).toHaveTextContent('My laptopRead and paper trading · ends in wxyz')
  })

  it('removes one only after a yes, and says so when it fails', async () => {
    const remove = vi.spyOn(tokensApi, 'remove').mockRejectedValueOnce(new ApiError(500, 'internal', 'Something went wrong.')).mockResolvedValue(undefined)
    const { user } = open([token(), token({ id: 't3', name: 'Server', expired: true, lastUsedAt: '2026-10-02T10:00:00Z' })])
    const items = within(await screen.findByRole('list', { name: 'Your access tokens' })).getAllByRole('listitem')
    expect(items[0]).toHaveTextContent('never used')
    expect(items[1]).toHaveTextContent('expired Dec 30, 2026')

    await user.click(screen.getByRole('button', { name: 'Remove Old laptop' }))
    await user.click(screen.getByRole('button', { name: 'Keep' }))
    expect(remove).not.toHaveBeenCalled()
    for (const _ of [1, 2]) {
      await user.click(await screen.findByRole('button', { name: 'Remove Old laptop' }))
      await user.click(screen.getByRole('button', { name: 'Yes, remove Old laptop' }))
      if (_ === 1) expect(await within(section()).findByRole('alert')).toHaveTextContent('Something went wrong.')
    }
    await waitFor(() => expect(screen.queryByText('Old laptop')).toBeNull())
    expect(remove).toHaveBeenLastCalledWith('t1')
    expect(section()).toHaveFocus()
  })

  it('reads the list again after a password change, which ends every token', async () => {
    vi.spyOn(api, 'changePassword').mockResolvedValue({ revoked: 0 })
    const { user, list } = open([token()])
    await screen.findByText('Old laptop')
    list.mockResolvedValue({ tokens: [], max: 10 })
    for (const [label, value] of [['Current password', 'old-password-123'], ['New password', 'a-brand-new-passphrase'], ['Confirm new password', 'a-brand-new-passphrase']] as const)
      await user.type(screen.getByLabelText(label), value)
    await user.click(screen.getByRole('button', { name: 'Change password' }))
    await waitFor(() => expect(screen.queryByText('Old laptop')).toBeNull())
  })

  it('offers no form at the cap, and a retry when the list fails', async () => {
    const { user, list } = open([token()], 1)
    expect(await screen.findByText(/the most you can keep/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Create token' })).toBeNull()

    list.mockRejectedValueOnce(new Error('offline'))
    renderPage(<Security />)
    await user.click(await screen.findByRole('button', { name: 'Try again' }))
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull())
  })
})
