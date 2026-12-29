import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import * as api from '../api'
import { SummarySheet } from './SummarySheet'

const answer = {
  points: [
    { text: 'Ana pita dolaziš li', message_id: 'M1', for_me: true },
    { text: '<b>Izlet</b> je u subotu', message_id: null, for_me: false },
  ],
  messages: 12,
  since_iso: '2026-12-28T10:00:00+01:00',
}

describe('SummarySheet', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })
  const open = (unread: number) => {
    const onJump = vi.fn()
    render(<SummarySheet jid="a@g.us" unread={unread} onClose={() => {}} onJump={onJump} />)
    return onJump
  }

  it('asks the AI only after a choice, shows the points as text and jumps to the message', async () => {
    const ask = vi.spyOn(api, 'summarizeChat').mockResolvedValue(answer)
    const onJump = open(12)
    expect(ask).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: '12 unread' }))
    expect(ask).toHaveBeenCalledWith('a@g.us', 12)
    fireEvent.click(await screen.findByRole('button', { name: /Waiting for you.*Ana pita/ }))
    expect(onJump).toHaveBeenCalledWith('M1')
    expect(screen.getByText(/^12 messages since /)).toBeTruthy()
    expect(screen.getByText('<b>Izlet</b> je u subotu').closest('button')).toBeNull()
  })

  it('offers no unread choice for one message or none, and caps a long one', () => {
    open(1)
    expect(screen.queryByRole('button', { name: /unread/ })).toBeNull()
    cleanup()
    open(480)
    expect(screen.getByRole('button', { name: 'Newest 200 of 480 unread' })).toBeTruthy()
  })

  it('says the time once for messages from today', async () => {
    const now = new Date()
    now.setSeconds(0, 0)
    vi.spyOn(api, 'summarizeChat').mockResolvedValue({ ...answer, since_iso: now.toISOString() })
    open(0)
    fireEvent.click(screen.getByRole('button', { name: 'Last 50 messages' }))
    expect(await screen.findByText(/^12 messages since \d\d:\d\d\. AI/)).toBeTruthy()
  })

  it('shows why it failed and can be tried again', async () => {
    vi.spyOn(api, 'summarizeChat').mockRejectedValue(new Error('This chat is local only'))
    open(0)
    fireEvent.click(screen.getByRole('button', { name: 'Last 50 messages' }))
    expect((await screen.findByRole('alert')).textContent).toBe('This chat is local only')
    expect((screen.getByRole('button', { name: 'Last 50 messages' }) as HTMLButtonElement).disabled).toBe(false)
  })
})
