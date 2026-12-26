import { act, fireEvent, render } from '@testing-library/react'
import { useRef } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useArrive } from './useArrive'

function Part({ here }: { here: boolean }) {
  const ref = useRef<HTMLDivElement>(null)
  useArrive(ref, here)
  return (
    <main id="main">
      <div data-testid="page">
        <div ref={ref}>the part</div>
      </div>
    </main>
  )
}

describe('useArrive', () => {
  const scroll = vi.fn()
  let grow: (() => void) | null = null
  let watched: Element | null = null
  const before = Element.prototype.scrollIntoView
  beforeEach(() => {
    scroll.mockClear()
    grow = watched = null
    Element.prototype.scrollIntoView = scroll
    vi.stubGlobal('ResizeObserver', class {
      constructor(run: () => void) {
        grow = run
      }
      observe(el: Element) {
        watched = el
      }
      disconnect() {
        grow = null
      }
    })
  })
  afterEach(() => {
    Element.prototype.scrollIntoView = before
    vi.useRealTimers()
  })

  it('stays with the part while the page above it still grows', () => {
    const { getByTestId, rerender } = render(<Part here={false} />)
    expect(scroll).not.toHaveBeenCalled()
    rerender(<Part here />)
    expect(scroll).toHaveBeenCalledTimes(1)
    expect(watched).toBe(getByTestId('page'))
    act(() => grow?.())
    expect(scroll).toHaveBeenCalledTimes(2)
  })

  it.each(['wheel', 'touchStart', 'pointerDown', 'keyDown'] as const)('lets go at the first %s', (event) => {
    render(<Part here />)
    fireEvent[event](document.body)
    expect(grow).toBeNull()
  })

  it('lets go after a while, and when the page is left', () => {
    vi.useFakeTimers()
    const { unmount } = render(<Part here />)
    act(() => void vi.advanceTimersByTime(8000))
    expect(grow).toBeNull()
    unmount()
    const second = render(<Part here />)
    expect(grow).not.toBeNull()
    second.unmount()
    expect(grow).toBeNull()
  })
})
