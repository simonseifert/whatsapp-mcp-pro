import { afterEach, describe, expect, it } from 'vitest'
import { applyLook, readLook, saveLook } from './looks'

const root = document.documentElement

afterEach(() => {
  localStorage.clear()
  delete root.dataset.me
  delete root.dataset.back
})

describe('looks', () => {
  it('starts with blue and waves, also for junk', () => {
    expect([readLook('me'), readLook('back')]).toEqual(['blue', 'waves'])
    localStorage.setItem('wa-me', 'neon')
    applyLook('me')
    expect(readLook('me')).toBe('blue')
    expect(root.dataset.me).toBeUndefined()
  })
  it('a choice is stored and shown; the default takes the attribute away again', () => {
    saveLook('me', 'amber')
    saveLook('back', 'plain')
    expect([readLook('me'), readLook('back')]).toEqual(['amber', 'plain'])
    expect([root.dataset.me, root.dataset.back]).toEqual(['amber', 'plain'])
    saveLook('me', 'blue')
    expect(root.dataset.me).toBeUndefined()
    expect(root.dataset.back).toBe('plain')
  })
})
