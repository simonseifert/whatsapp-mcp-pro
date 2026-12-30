import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import * as api from '../api'
import { Translation } from './Translation'

let translate: ReturnType<typeof vi.spyOn>
beforeEach(() => {
  localStorage.clear()
  translate = vi.spyOn(api, 'translateMessage')
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it('shows the translation, and asks once however often the bubble comes back', async () => {
  translate.mockResolvedValue('Hello')
  render(<Translation chat="c" id="once" text="Bok" />)
  await screen.findByText('Hello')
  cleanup()
  render(<Translation chat="c" id="once" text="Bok" />)
  await screen.findByText('Hello')
  expect(translate).toHaveBeenCalledTimes(1)
})

it('another language is asked for and remembered', async () => {
  translate.mockResolvedValueOnce('Hello').mockResolvedValueOnce('Hallo')
  render(<Translation chat="c" id="lang" text="Bok" />)
  await screen.findByText('Hello')
  fireEvent.change(screen.getByRole('combobox', { name: 'Translate to' }), { target: { value: 'de' } })
  await screen.findByText('Hallo')
  expect(translate).toHaveBeenLastCalledWith('c', 'lang', 'de')
  cleanup()
  translate.mockResolvedValueOnce('Tschüss')
  render(<Translation chat="c" id="lang2" text="Bok" />)
  await screen.findByText('Tschüss')
  expect(translate).toHaveBeenLastCalledWith('c', 'lang2', 'de')
})

it('a failure can be tried again, and the same language says so', async () => {
  translate.mockRejectedValueOnce(new Error("AI didn't answer in time")).mockResolvedValueOnce(null)
  render(<Translation chat="c" id="fail" text="Bok" />)
  expect((await screen.findByRole('alert')).textContent).toContain("AI didn't answer in time")
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  await screen.findByText('Already in this language')
})
