import { describe, expect, it } from 'vitest'
import { withNewest, withOlder, type Paged } from './paged'

type R = { id: string; createdAt: string; v?: string }
// Rows are numbered by age: 9 is newer than 1, one second apart.
const row = (n: number, v?: string): R => ({ id: `r${n}`, createdAt: new Date(1_790_000_000_000 + n * 1000).toISOString(), ...(v ? { v } : {}) })
const list = (ns: number[], next: string | null): Paged<R> => ({ rows: ns.map((n) => row(n)), next })
const ids = (p: Paged<R> | null) => p?.rows.map((r) => Number(r.id.slice(1)))

describe('withNewest', () => {
  it('starts from the first page', () => {
    const first = list([5, 4], 'c4')
    expect(withNewest(null, first)).toBe(first)
  })

  it('puts new rows on top, updates known ones and keeps the loaded pages and their cursor', () => {
    const got = withNewest(list([5, 4, 3, 2], 'c2'), { rows: [row(6), row(5, 'changed')], next: 'c5' })
    expect(ids(got)).toEqual([6, 5, 4, 3, 2])
    expect(got.rows[1].v).toBe('changed')
    expect(got.next).toBe('c2')
    expect(withNewest(list([5, 4, 3], null), list([6, 5], 'c5'))).toEqual(list([6, 5, 4, 3], null)) // the end stays the end
  })

  it('drops a row the newest page no longer holds, wherever that page now ends', () => {
    expect(ids(withNewest(list([5, 4, 3, 2, 1], 'c1'), list([5, 3], 'c3')))).toEqual([5, 3, 2, 1])
    expect(withNewest(list([5, 4], 'c4'), list([5, 3], 'c3'))).toEqual(list([5, 3], 'c3')) // row 3 was not loaded: its cursor counts
  })

  it('keeps rows that share the last timestamp', () => {
    const at = row(1).createdAt
    const tied = (id: string) => ({ id, createdAt: at })
    expect(withNewest({ rows: [tied('a'), tied('b'), tied('c')], next: null }, { rows: [tied('a'), tied('b')], next: 'cb' }).rows.map((r) => r.id)).toEqual(['a', 'b', 'c'])
  })

  it('starts again after a reset, or when a whole page is new and the loaded rows may not join on', () => {
    expect(withNewest(list([5, 4, 3], 'c3'), list([], null)).rows).toEqual([])
    expect(ids(withNewest(list([5, 4, 3], 'c3'), list([9], null)))).toEqual([9])
    expect(withNewest(list([3, 2, 1], null), list([9, 8], 'c8'))).toEqual(list([9, 8], 'c8'))
  })
})

describe('withOlder', () => {
  it('appends the next page once', () => {
    const two = withOlder(list([5, 4], 'c4'), 'c4', list([4, 3, 2], null))
    expect(two).toEqual(list([5, 4, 3, 2], null))
    expect(withOlder(two, 'c4', list([3, 2], null))).toBe(two) // a second answer for the same cursor
  })

  it('ignores a page of a list that started again', () => {
    const fresh = list([9], 'c9')
    expect(withOlder(fresh, 'c4', list([3], null))).toBe(fresh)
    expect(withOlder(null, 'c4', list([3], null))).toBeNull()
  })
})
