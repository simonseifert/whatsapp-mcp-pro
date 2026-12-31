import { describe, expect, it } from 'vitest'
import { formatDue } from './format'
import { localInput, reminderChoices } from './reminderTimes'

const at = (now: Date) => Object.fromEntries(reminderChoices(now).map((c) => [c.label, localInput(c.at)]))

describe('reminder times', () => {
  it('offers times relative to a weekday morning', () => {
    expect(at(new Date(2026, 11, 30, 10, 15))).toEqual({
      'In 1 hour': '2026-12-30T11:15',
      'In 3 hours': '2026-12-30T13:15',
      'This evening': '2026-12-30T19:00',
      'Tomorrow morning': '2026-12-31T09:00',
      'Next Monday': '2027-01-04T09:00',
    })
  })
  it('drops this evening late in the day, and next Monday on a Sunday', () => {
    expect(Object.keys(at(new Date(2027, 0, 3, 18, 0)))).toEqual(['In 1 hour', 'In 3 hours', 'Tomorrow morning'])
  })
  it('on a Monday means the Monday after', () => {
    expect(at(new Date(2027, 0, 4, 8, 0))['Next Monday']).toBe('2027-01-11T09:00')
  })
  it('keeps nine in the morning across a clock change', () => {
    expect(at(new Date(2027, 2, 27, 12, 0))['Tomorrow morning']).toBe('2027-03-28T09:00')
  })
})

describe('formatDue', () => {
  const now = new Date(2026, 11, 30, 10, 0)
  const due = (...d: [number, number, number, number, number]) => formatDue(new Date(...d).getTime() / 1000, now)
  it('names the day the way people do', () => {
    expect(due(2026, 11, 30, 19, 0)).toBe('19:00')
    expect(due(2026, 11, 31, 9, 0)).toBe('Tomorrow 09:00')
    expect(due(2027, 0, 4, 9, 0)).toBe('Monday 09:00')
    expect(due(2027, 1, 14, 9, 0)).toBe('14 Feb 2027, 09:00')
    expect(due(2026, 11, 29, 9, 0)).toBe('Yesterday 09:00')
    expect(due(2026, 11, 20, 9, 0)).toBe('20 Dec 2026, 09:00')
  })
})
