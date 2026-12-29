import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { SendResult } from '../api'
import type { PollView } from '../api-types'
import { Poll } from './Poll'

afterEach(cleanup)

const poll = (mine: string[], max = 1): PollView => ({
  question: 'Kad?',
  max_choices: max,
  total: 2 + Number(mine.length > 0),
  options: [
    { text: 'Pet', votes: 2 + Number(mine.includes('Pet')), mine: mine.includes('Pet') },
    { text: 'Sub', votes: Number(mine.includes('Sub')), mine: mine.includes('Sub') },
    { text: 'Ned', votes: Number(mine.includes('Ned')), mine: mine.includes('Ned') },
  ],
})
const ok = () => vi.fn(async (): Promise<SendResult> => ({ ok: true, message_id: null }))
const option = (name: RegExp) => screen.getByRole('button', { name })
const tap = (name: RegExp) => act(async () => void fireEvent.click(option(name)))

describe('Poll', () => {
  it('is read-only without onVote', () => {
    render(<Poll poll={poll([])} />)
    expect(screen.queryByRole('button')).toBeNull()
    expect(screen.getByText('2 votes')).toBeTruthy()
  })

  it('single choice: a tap moves my vote, a second tap takes it back', async () => {
    const onVote = ok()
    render(<Poll poll={poll(['Pet'])} onVote={onVote} />)
    await tap(/^Sub/)
    expect(onVote).toHaveBeenLastCalledWith(['Sub'])
    expect(option(/^Pet, 2 votes/).getAttribute('aria-pressed')).toBe('false')
    expect(option(/^Sub, 1 vote$/).getAttribute('aria-pressed')).toBe('true')
    expect(screen.getByText('3 votes')).toBeTruthy()
    await tap(/^Sub/)
    expect(onVote).toHaveBeenLastCalledWith([])
    expect(screen.getByText('2 votes')).toBeTruthy()
  })

  it('several choices: taps add up to the limit', async () => {
    const onVote = ok()
    render(<Poll poll={poll([], 2)} onVote={onVote} />)
    await tap(/^Pet/)
    await tap(/^Ned/)
    expect(onVote).toHaveBeenLastCalledWith(['Pet', 'Ned'])
    await tap(/^Sub/)
    expect(onVote).toHaveBeenCalledTimes(2)
    expect(screen.getByRole('alert').textContent).toBe('You can pick up to 2')
  })

  it('a refused vote goes back and says so', async () => {
    const onVote = vi.fn(async (): Promise<SendResult> => ({ ok: false, error: 'Not sent: limit', retryable: true }))
    render(<Poll poll={poll(['Pet'])} onVote={onVote} />)
    await tap(/^Sub/)
    expect(option(/^Pet/).getAttribute('aria-pressed')).toBe('true')
    expect(screen.getByRole('alert').textContent).toBe('Not counted: limit')
  })

  it("the server's word wins once my answer there changes", async () => {
    const view = render(<Poll poll={poll([])} onVote={ok()} />)
    await tap(/^Pet/)
    view.rerender(<Poll poll={poll(['Pet'])} onVote={ok()} />)
    expect(option(/^Pet, 3 votes/)).toBeTruthy() // not counted twice
    view.rerender(<Poll poll={poll(['Ned'])} onVote={ok()} />) // changed on the phone
    expect(option(/^Ned/).getAttribute('aria-pressed')).toBe('true')
    expect(option(/^Pet/).getAttribute('aria-pressed')).toBe('false')
  })
})
