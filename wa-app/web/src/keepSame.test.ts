import { describe, expect, it } from 'vitest'
import { keepSame } from './keepSame'

const key = (x: { id: string }) => x.id

describe('keepSame', () => {
  const old = [{ id: 'a', n: 1 }, { id: 'b', n: 2 }]
  it('returns the old array when nothing changed', () => {
    expect(keepSame(old, structuredClone(old), key)).toBe(old)
  })
  it('replaces only what changed and follows the new order', () => {
    const next = keepSame(old, [{ id: 'b', n: 3 }, { id: 'a', n: 1 }, { id: 'c', n: 0 }], key)
    expect(next).toEqual([{ id: 'b', n: 3 }, { id: 'a', n: 1 }, { id: 'c', n: 0 }])
    expect(next[1]).toBe(old[0])
  })
  it('notices a removal', () => {
    expect(keepSame(old, [{ id: 'a', n: 1 }], key)).toEqual([{ id: 'a', n: 1 }])
  })
})
