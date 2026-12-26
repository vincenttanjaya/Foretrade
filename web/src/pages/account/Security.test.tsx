import { screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { api, ApiError } from '../../lib/api'
import * as fx from '../../test/fixtures'
import { renderPage, stubSession } from '../../test/utils'
import { Security } from './Security'

vi.mock('../../lib/push', async (real) => ({ ...(await real<typeof import('../../lib/push')>()), thisDevice: () => 'd1' }))

const OLD = 'old-password-123'
const NEW = 'a-brand-new-passphrase'

function open(managed = false) {
  stubSession().me.mockResolvedValue({ user: { ...fx.user, managed }, credits: fx.credits })
  return renderPage(<Security />)
}
const current = () => screen.getByLabelText('Current password')
const next = () => screen.getByLabelText('New password')
const confirm = () => screen.getByLabelText('Confirm new password')
const submit = () => screen.getByRole('button', { name: 'Change password' })

async function fill(user: ReturnType<typeof renderPage>['user'], values: [string, string, string]) {
  await screen.findByRole('form', { name: 'Change password' })
  for (const [field, value] of [[current(), values[0]], [next(), values[1]], [confirm(), values[2]]] as const) {
    await user.clear(field)
    if (value) await user.type(field, value)
  }
  await user.click(submit())
}

describe('Account security', () => {
  it('changes the password, clears the form and says how many sessions ended', async () => {
    const change = vi.spyOn(api, 'changePassword').mockResolvedValue({ revoked: 2, devices: 1 })
    const { user, container } = open()
    await user.click(await screen.findByRole('button', { name: 'Show new password' }))
    await fill(user, [OLD, NEW, NEW])
    expect(change).toHaveBeenCalledExactlyOnceWith(OLD, NEW, 'd1') // this browser keeps its notifications
    expect(await screen.findByRole('status')).toHaveTextContent("Password changed. You're still signed in here, and 2 other sessions were signed out. Notifications ended on 1 other device.")
    for (const field of [current(), next(), confirm()]) expect(field).toHaveValue('')
    expect(next()).toHaveAttribute('type', 'password') // shown before, hidden again for the next one

    // What a password manager needs to update the right login.
    expect(current()).toHaveAttribute('autocomplete', 'current-password')
    expect(next()).toHaveAttribute('autocomplete', 'new-password')
    expect(confirm()).toHaveAttribute('autocomplete', 'new-password')
    expect(container.querySelector('input[autocomplete="username"]')).toHaveValue(fx.user.email)
  })

  it('explains each problem next to its field and sends nothing', async () => {
    const change = vi.spyOn(api, 'changePassword')
    const { user } = open()
    for (const [values, field, message] of [
      [['', NEW, NEW], current, 'Enter your current password.'],
      [[OLD, 'short', 'short'], next, 'Use at least 12 characters.'],
      [[OLD, 'é'.repeat(37), 'é'.repeat(37)], next, 'Use at most 72 characters (fewer with accents or emoji).'],
      [[OLD, ' '.repeat(12), ' '.repeat(12)], next, "A password can't be only spaces."],
      [[OLD, OLD, OLD], next, 'Choose a password you are not using now.'],
      [[OLD, NEW, `${NEW}x`], confirm, "The two passwords don't match."],
    ] as [[string, string, string], () => HTMLElement, string][]) {
      await fill(user, values)
      expect(field()).toHaveAccessibleDescription(message)
      expect(field()).toBeInvalid()
      expect(field()).toHaveFocus()
    }
    await user.type(confirm(), 'y') // typing clears the field's error
    expect(confirm()).toBeValid()
    expect(change).not.toHaveBeenCalled()
  })

  it('puts a wrong current password on its field, and keeps what was typed', async () => {
    vi.spyOn(api, 'changePassword').mockRejectedValue(new ApiError(400, 'wrong_password', 'The current password is wrong.'))
    const { user } = open()
    await fill(user, ['not-my-password', NEW, NEW])
    await waitFor(() => expect(current()).toHaveAccessibleDescription("That isn't your current password."))
    expect(current()).toHaveFocus()
    expect(next()).toHaveValue(NEW)
  })

  it('shows other refusals on the form', async () => {
    const change = vi.spyOn(api, 'changePassword')
    const { user } = open()
    for (const [err, message] of [
      [new ApiError(429, 'rate_limited', 'x'), 'Too many attempts. Wait a few minutes, then try again.'],
      [new ApiError(409, 'conflict', 'The account changed in the meantime. Try again.'), 'The account changed in the meantime. Try again.'],
      [new ApiError(0, 'network', 'Cannot reach the server.'), 'Cannot reach the server.'],
      [new Error('boom'), 'Could not change your password. Please try again.'],
    ] as [Error, string][]) {
      change.mockRejectedValueOnce(err)
      await fill(user, [OLD, NEW, NEW])
      expect(await screen.findByText(message)).toHaveAttribute('role', 'alert')
      await waitFor(() => expect(submit()).toBeEnabled())
    }
  })

  it('shows and hides each password on its own', async () => {
    const { user } = open()
    await user.click(await screen.findByRole('button', { name: 'Show new password' }))
    expect(next()).toHaveAttribute('type', 'text')
    expect(current()).toHaveAttribute('type', 'password')
    await user.click(screen.getByRole('button', { name: 'Hide new password' }))
    expect(next()).toHaveAttribute('type', 'password')
  })

  it("says up front that the server sets a managed account's password, and still signs out other sessions", async () => {
    vi.spyOn(api, 'revokeOtherSessions').mockResolvedValue({ revoked: 1, devices: 2 })
    const { user } = open(true)
    expect(await screen.findByText(/set in the server's environment/)).toBeInTheDocument()
    expect(screen.queryByRole('form', { name: 'Change password' })).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Sign out other sessions' }))
    await user.click(screen.getByRole('button', { name: 'Sign out others' }))
    expect(await screen.findByText('Signed out 1 other session. Notifications ended on 2 other devices.')).toBeInTheDocument()
  })

  it('asks before signing out the others, and keeps a failure in the dialog', async () => {
    const revoke = vi.spyOn(api, 'revokeOtherSessions').mockRejectedValueOnce(new ApiError(500, 'internal', '')).mockResolvedValueOnce({ revoked: 0 })
    const { user } = open()
    const start = await screen.findByRole('button', { name: 'Sign out other sessions' })
    await user.click(start)
    const dialog = () => screen.getByRole('dialog', { name: 'Sign out other sessions?' })
    expect(dialog()).toHaveTextContent('Access tokens keep working') // whoever clears out a stranger must know to remove those too
    await user.click(within(dialog()).getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(revoke).not.toHaveBeenCalled()

    await user.click(start)
    await user.click(within(dialog()).getByRole('button', { name: 'Sign out others' }))
    expect(await within(dialog()).findByRole('alert')).toHaveTextContent('Could not sign out the other sessions. Please try again.')
    await user.click(within(dialog()).getByRole('button', { name: 'Sign out others' }))
    expect(await screen.findByText("You weren't signed in anywhere else.")).toBeInTheDocument()
    expect(screen.queryByRole('dialog')).toBeNull()
  })
})
