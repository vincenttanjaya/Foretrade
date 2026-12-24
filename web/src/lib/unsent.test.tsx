import { act, screen, waitFor } from '@testing-library/react'
import type { UserEvent } from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { App } from '../App'
import * as fx from '../test/fixtures'
import { currentPath, renderPage, stubSession } from '../test/utils'
import { api, ApiError } from './api'

const lazyChunk = { timeout: 10_000 }
const unauthorized = () => new Response(JSON.stringify({ error: { code: 'unauthorized', message: 'Sign in to continue' } }), { status: 401, headers: { 'Content-Type': 'application/json' } })

/** The next request, here any poll or read, finds the session over. */
async function expire() {
  vi.mocked(fetch).mockImplementation(async () => unauthorized())
  await act(() => api.trades(1).catch(() => {}))
  await waitFor(() => expect(currentPath()).toBe('/login'))
}

async function signIn(user: UserEvent, as = fx.user) {
  vi.mocked(fetch).mockRejectedValue(new TypeError('not stubbed')) // no more 401s
  vi.mocked(api.me).mockResolvedValue({ user: as, credits: fx.credits })
  vi.spyOn(api, 'login').mockResolvedValue({ user: as })
  await user.type(screen.getByLabelText('Email'), as.email)
  await user.type(screen.getByLabelText('Password'), 'pw')
  await user.click(screen.getByRole('button', { name: 'Sign in' }))
}

async function agent() {
  stubSession()
  vi.spyOn(api, 'chats').mockResolvedValue({ chats: [] })
  vi.spyOn(api, 'brief').mockResolvedValue({ brief: null })
  const { user } = renderPage(<App />)
  return { user, box: await screen.findByRole('textbox', { name: 'Message the agent' }, lazyChunk) }
}
const composer = () => screen.findByRole('textbox', { name: 'Message the agent' }, lazyChunk)

describe('text typed when the session expires', () => {
  it('is back in the composer after the same person signs in again', async () => {
    const { user, box } = await agent()
    await user.type(box, 'Compare BTC and ETH since March')
    await expire()
    await signIn(user)
    expect(await composer()).toHaveValue('Compare BTC and ETH since March')
  })

  it('is back when sending it is what found the session over', async () => {
    const { user, box } = await agent()
    vi.mocked(fetch).mockImplementation(async (url) => {
      if (String(url).endsWith('/api/chat/stream')) return unauthorized()
      throw new TypeError('not stubbed')
    })
    vi.mocked(api.me).mockRejectedValue(new ApiError(401, 'unauthorized', 'Sign in to continue'))
    await user.type(box, 'Is SOL overbought?{Enter}')
    await waitFor(() => expect(currentPath()).toBe('/login'))
    await signIn(user)
    expect(await composer()).toHaveValue('Is SOL overbought?')
  })

  it('is not shown to someone else, nor after signing out', async () => {
    const { user, box } = await agent()
    await user.type(box, 'My private question')
    await expire()
    await signIn(user, { ...fx.user, id: 'u2', email: 'other@example.com' })
    expect(await composer()).toHaveValue('')

    await user.type(await composer(), 'Theirs')
    vi.spyOn(api, 'logout').mockResolvedValue(undefined)
    await user.click(screen.getByRole('button', { name: 'Log out', hidden: true }))
    await waitFor(() => expect(currentPath()).toBe('/login'))
    await signIn(user, { ...fx.user, id: 'u2', email: 'other@example.com' })
    expect(await composer()).toHaveValue('')
  })

  it('keeps a forecast draft that took minutes to write', async () => {
    stubSession()
    const { user } = renderPage(<App />, { route: '/forecasts/new' })
    await user.type(await screen.findByRole('textbox', { name: 'Your rough idea' }, lazyChunk), 'Will ETH pass $10k in 2027?')
    await user.click(screen.getByRole('button', { name: 'Create manually' }))
    await user.click(screen.getByRole('button', { name: 'Continue to Ask' }))
    await expire()
    await signIn(user)
    expect(await screen.findByText('Forecast desk · Manual draft', undefined, lazyChunk)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Continue to Ask' }))
    expect(screen.getByLabelText('Question')).toHaveValue('Will ETH pass $10k in 2027?')
  })
})
