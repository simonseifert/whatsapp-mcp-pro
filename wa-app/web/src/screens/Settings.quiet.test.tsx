import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../api'
import { Settings } from './Settings'

const toggle = () => screen.getByRole('switch', { name: 'Read without blue ticks' }) as HTMLInputElement

describe('Settings: read without blue ticks', () => {
  beforeEach(() => {
    vi.spyOn(api, 'apiFetch').mockResolvedValue({})
    vi.spyOn(api, 'fetchBackends').mockResolvedValue({ backends: [], default_id: null })
  })
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('shows what the server has, and is on only once the server saved it', async () => {
    vi.spyOn(api, 'fetchQuietRead').mockResolvedValue(false)
    let saved: (quiet: boolean) => void = () => undefined
    const save = vi.spyOn(api, 'saveQuietRead').mockReturnValue(new Promise((r) => (saved = r)))
    render(<Settings onLogout={() => {}} />)
    expect(toggle().disabled).toBe(true)
    await waitFor(() => expect(toggle().disabled).toBe(false))
    fireEvent.click(toggle())
    expect(save).toHaveBeenCalledWith(true)
    expect(toggle().checked).toBe(false)
    saved(true)
    await waitFor(() => expect(toggle().checked).toBe(true))
  })

  it('stays as it was and says so when saving fails', async () => {
    vi.spyOn(api, 'fetchQuietRead').mockResolvedValue(true)
    vi.spyOn(api, 'saveQuietRead').mockRejectedValue(new Error('offline'))
    render(<Settings onLogout={() => {}} />)
    await waitFor(() => expect(toggle().checked).toBe(true))
    fireEvent.click(toggle())
    expect(await screen.findByText("Couldn't save, nothing changed")).toBeTruthy()
    expect(toggle().checked).toBe(true)
  })
})
