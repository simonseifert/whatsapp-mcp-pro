import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../api'
import { ReminderSheet } from './ReminderSheet'

describe('ReminderSheet', () => {
  beforeEach(() => {
    vi.spyOn(api, 'fetchReminders').mockResolvedValue({ reminders: [], push: true })
    vi.spyOn(api, 'createReminder').mockResolvedValue(undefined)
  })
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('saves a ready time for the message and closes', async () => {
    const onClose = vi.fn()
    render(<ReminderSheet jid="a@s" messageId="m1" onClose={onClose} />)
    const before = Date.now() / 1000
    fireEvent.click(screen.getByRole('button', { name: /^In 1 hour/ }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    const [jid, due, message] = vi.mocked(api.createReminder).mock.calls[0]!
    expect([jid, message]).toEqual(['a@s', 'm1'])
    expect(Math.abs(due - before - 3600)).toBeLessThan(5)
  })

  it('takes a time of my own', async () => {
    render(<ReminderSheet jid="a@s" onClose={() => {}} />)
    const save = screen.getByRole<HTMLButtonElement>('button', { name: 'Set reminder' })
    expect(save.disabled).toBe(true)
    fireEvent.change(screen.getByLabelText('Another time'), { target: { value: '2030-05-01T08:30' } })
    fireEvent.click(save)
    await waitFor(() =>
      expect(api.createReminder).toHaveBeenCalledWith('a@s', new Date(2030, 4, 1, 8, 30).getTime() / 1000, undefined),
    )
  })

  it('stays open with the reason when it cannot be saved', async () => {
    vi.mocked(api.createReminder).mockRejectedValue(new api.ApiError(422, 'Pick a time in the future'))
    const onClose = vi.fn()
    render(<ReminderSheet jid="a@s" onClose={onClose} />)
    fireEvent.click(screen.getByRole('button', { name: /^In 3 hours/ }))
    expect((await screen.findByRole('alert')).textContent).toBe('Pick a time in the future')
    expect(onClose).not.toHaveBeenCalled()
  })

  it('says when no device gets notifications', async () => {
    vi.mocked(api.fetchReminders).mockResolvedValue({ reminders: [], push: false })
    render(<ReminderSheet jid="a@s" onClose={() => {}} />)
    expect(await screen.findByText(/Notifications are off on all your devices/)).toBeTruthy()
  })
})
