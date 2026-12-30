import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { afterEach, expect, it, vi } from 'vitest'
import * as api from '../api'
import type { CallItem } from '../api-types'
import { Calls, toLines } from './Calls'

const call = (id: string, over: Partial<CallItem> = {}): CallItem => ({
  id,
  chat_jid: '385910000001@s.whatsapp.net',
  name: 'Ana Kovačević',
  kind: 'private',
  avatar_url: '',
  direction: 'incoming',
  video: false,
  outcome: 'missed',
  started_iso: '2026-11-20T10:00:00+01:00',
  ...over,
})
const show = () =>
  render(
    <MemoryRouter>
      <Calls />
    </MemoryRouter>,
  )

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it('folds only calls in a row that are alike', () => {
  const lines = toLines([
    call('1'),
    call('2'),
    call('3', { outcome: 'answered' }),
    call('4'),
    call('5', { started_iso: '2026-11-19T10:00:00+01:00' }),
    call('6', { chat_jid: 'x', started_iso: '2026-11-19T10:00:00+01:00' }),
  ])
  expect(lines.map((l) => [l.call.id, l.count])).toEqual([['1', 2], ['3', 1], ['4', 1], ['5', 1], ['6', 1]])
})

it('an unknown outcome is just an incoming call', async () => {
  vi.spyOn(api, 'fetchCalls').mockResolvedValue({ calls: [call('1', { outcome: 'unknown' })], next: null })
  show()
  expect(await screen.findByText(/^Incoming/)).toBeTruthy()
})

it('never calls a call missed when it may be one I placed', async () => {
  vi.spyOn(api, 'fetchCalls').mockResolvedValue({
    calls: [call('1', { direction: 'unknown' }), call('2', { direction: 'outgoing' })],
    next: null,
  })
  show()
  expect(await screen.findByText(/^Not answered/)).toBeTruthy()
  expect(screen.getByText(/^Outgoing/)).toBeTruthy()
  expect(screen.queryByText(/^Missed/)).toBeNull()
})

it('loads older calls, and offers another try after a failure', async () => {
  const fetchCalls = vi.spyOn(api, 'fetchCalls').mockRejectedValueOnce(new Error('x'))
  fetchCalls.mockResolvedValueOnce({ calls: [call('1')], next: 'c' })
  fetchCalls.mockResolvedValueOnce({ calls: [call('2', { name: 'Ivo', chat_jid: 'i' })], next: null })
  show()
  fireEvent.click(await screen.findByRole('button', { name: 'Try again' }))
  fireEvent.click(await screen.findByRole('button', { name: 'Show more' }))
  await screen.findByText('Ivo')
  expect(fetchCalls).toHaveBeenLastCalledWith('c')
  expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull()
})
