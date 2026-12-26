import { act, renderHook } from '@testing-library/react'
import { createMemoryRouter, RouterProvider } from 'react-router'
import type { ReactNode } from 'react'
import { describe, expect, it } from 'vitest'
import { useQuery } from './useQuery'

const at = (url: string) => {
  let router!: ReturnType<typeof createMemoryRouter>
  const wrapper = ({ children }: { children: ReactNode }) => {
    router ??= createMemoryRouter([{ path: '*', element: children }], { initialEntries: [url] })
    return <RouterProvider router={router} />
  }
  return { ...renderHook(() => useQuery(), { wrapper }), address: () => router.state.location.search, go: (to: string) => router.navigate(to) }
}

describe('useQuery', () => {
  it('keeps both of two changes made before the page is drawn again', async () => {
    const { result, address } = at('/ideas?show=all')
    await act(async () => {
      result.current[1]({ sort: 'pe' })
      result.current[1]({ sector: 'Health care' })
    })
    expect(address()).toBe('?show=all&sort=pe&sector=Health+care')
    expect(result.current[0].get('sort')).toBe('pe')
  })

  it('builds on what was chosen while an earlier setter waited', async () => {
    const { result, address } = at('/ideas')
    const typed = result.current[1] // a search that is still being typed
    await act(async () => result.current[1]({ region: 'asia' }))
    await act(async () => typed({ q: 'pfizer' }))
    expect(address()).toBe('?region=asia&q=pfizer')
  })

  it('removes what is empty, and follows an address changed elsewhere', async () => {
    const { result, address, go } = at('/ideas?q=a&sort=pe')
    await act(async () => result.current[1]({ q: '' }))
    expect(address()).toBe('?sort=pe')
    await act(async () => void (await go('/ideas?show=saved')))
    await act(async () => result.current[1]({ sort: 'fall' }))
    expect(address()).toBe('?show=saved&sort=fall')
  })
})
