import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../api'
import { DateSheet } from './DateSheet'

const FIRST = new Date(2021, 2, 3, 14).toISOString()

describe('DateSheet', () => {
  beforeEach(() => {
    vi.spyOn(api, 'findDate').mockImplementation(async (_jid, from) =>
      from ? { id: 'found', timestamp_iso: from.toISOString() } : { id: 'first', timestamp_iso: FIRST },
    )
  })
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('looks up the start of the picked day in local time and jumps there', async () => {
    const onJump = vi.fn()
    render(<DateSheet jid="a@s" onJump={onJump} onClose={() => {}} />)
    const go = screen.getByRole<HTMLButtonElement>('button', { name: 'Go' })
    expect(go.disabled).toBe(true)
    const day = screen.getByLabelText<HTMLInputElement>('Day')
    await waitFor(() => expect(day.min).toBe('2021-03-03'))
    fireEvent.change(day, { target: { value: '2024-05-01' } })
    fireEvent.click(go)
    await waitFor(() => expect(onJump).toHaveBeenCalledWith('found'))
    expect(api.findDate).toHaveBeenLastCalledWith('a@s', new Date(2024, 4, 1))
  })

  it('goes to the first message in one tap', async () => {
    const onJump = vi.fn()
    render(<DateSheet jid="a@s" onJump={onJump} onClose={() => {}} />)
    fireEvent.click(await screen.findByRole('button', { name: /First message.*3 Mar 2021/ }))
    expect(onJump).toHaveBeenCalledWith('first')
  })

  it('stays open with the reason when the day cannot be looked up', async () => {
    vi.mocked(api.findDate).mockRejectedValue(new api.ApiError(404, 'No messages in this chat yet'))
    const onJump = vi.fn()
    render(<DateSheet jid="a@s" onJump={onJump} onClose={() => {}} />)
    fireEvent.change(screen.getByLabelText('Day'), { target: { value: '2024-05-01' } })
    fireEvent.click(screen.getByRole('button', { name: 'Go' }))
    expect((await screen.findByRole('alert')).textContent).toBe('No messages in this chat yet')
    expect(onJump).not.toHaveBeenCalled()
  })
})
