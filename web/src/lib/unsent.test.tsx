import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import type { UserEvent } from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { App } from '../App'
import { CSV_TEXT } from '../test/documents'
import * as fx from '../test/fixtures'
import { imageBrowser, pngFile } from '../test/image-browser'
import { JPEG_BYTES } from '../test/image-fixtures'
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

  const attach = async (...files: File[]) => {
    fireEvent.change(screen.getByLabelText('Attach files or photos'), { target: { files } })
    await waitFor(() => expect(screen.getByRole('button', { name: 'Send message' })).toBeEnabled()) // converted
  }
  const attached = async () => {
    await composer()
    return within(screen.getByRole('list', { name: 'Attached files' })).getAllByRole('listitem').map((li) => li.textContent)
  }

  it('comes back with the files that were attached to it', async () => {
    imageBrowser(JPEG_BYTES)
    const { user, box } = await agent()
    await user.type(box, 'What does this say?')
    await attach(pngFile(), new File([CSV_TEXT], 'prices.csv', { type: 'text/csv' }))
    const before = await attached()
    expect(before).toHaveLength(2)
    await expire()
    await signIn(user)
    expect(await composer()).toHaveValue('What does this say?')
    expect(await attached()).toEqual(before)
    expect(screen.getByAltText('Preview chart.png')).toHaveAttribute('src', expect.stringMatching(/^data:image\/png;base64,/)) // its blob went with the page
    expect(screen.getByRole('button', { name: 'Send message' })).toBeEnabled()
  })

  it('comes back with its files when sending it is what found the session over', async () => {
    const { user, box } = await agent()
    await user.type(box, 'Read this')
    await attach(new File([CSV_TEXT], 'prices.csv', { type: 'text/csv' }))
    vi.mocked(fetch).mockImplementation(async () => unauthorized())
    vi.mocked(api.me).mockRejectedValue(new ApiError(401, 'unauthorized', 'Sign in to continue'))
    await user.click(screen.getByRole('button', { name: 'Send message' }))
    await waitFor(() => expect(currentPath()).toBe('/login'))
    await signIn(user)
    expect(await composer()).toHaveValue('Read this')
    expect(await attached()).toEqual([expect.stringContaining('prices.csv')])
  })

  it('is not shown to someone else, nor after signing out', async () => {
    const { user, box } = await agent()
    await user.type(box, 'My private question')
    await attach(new File([CSV_TEXT], 'private.csv', { type: 'text/csv' }))
    await expire()
    await signIn(user, { ...fx.user, id: 'u2', email: 'other@example.com' })
    expect(await composer()).toHaveValue('')
    expect(screen.queryByRole('list', { name: 'Attached files' })).toBeNull()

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
