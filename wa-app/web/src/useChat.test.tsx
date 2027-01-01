import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from './api'
import type { ChatDetail, LiveEvent, MessageView, MessagesResponse } from './api-types'
import * as live from './live'
import { KEEP_LOADED, MAX_LOADED } from './liveMessages'
import { useChat } from './useChat'

const JID = 'a@s.whatsapp.net'
const msg = (id: string, iso: string): MessageView => ({ id, chat_jid: JID, timestamp_iso: iso, text: id }) as MessageView
const detail = { chat: { jid: JID, unread: 1 }, members_line: null } as unknown as ChatDetail

describe('useChat', () => {
  let emit: (event: LiveEvent) => void
  let release: () => void
  beforeEach(() => {
    vi.spyOn(live, 'subscribeLive').mockImplementation((listener) => {
      emit = listener
      return () => {}
    })
    const gate = new Promise<void>((resolve) => (release = resolve))
    vi.spyOn(api, 'apiFetch').mockImplementation(async (path: string) => {
      await gate
      if (path.endsWith('/messages')) {
        return { messages: [msg('m1', '2026-11-22T10:00:00+01:00')], has_more: false } satisfies MessagesResponse
      }
      return detail
    })
  })
  afterEach(() => vi.restoreAllMocks())

  it('applies a live message that arrived while the first load was still running', async () => {
    const arrivals: string[] = []
    const { result } = renderHook(() => useChat(JID, (m) => arrivals.push(m.id)))
    expect(result.current.status).toBe('loading')
    act(() => emit({ name: 'message', data: { chat_jid: JID, message: msg('m2', '2026-11-22T10:05:00+01:00') } }))
    await act(async () => release())
    await waitFor(() => expect(result.current.status).toBe('ready'))
    expect(result.current.messages.map((m) => m.id)).toEqual(['m1', 'm2'])
    expect(arrivals).toEqual(['m2'])
  })

  it('reads on from a window, and takes live messages again once it reaches the end', async () => {
    const pages: Record<string, unknown> = {
      'around=m1': { messages: [msg('m1', '2026-11-22T10:00:00Z')], has_more: true, has_newer: true },
      'after=2026-11-22T10%3A00%3A00Z': {
        messages: [msg('m1', '2026-11-22T10:00:00Z'), msg('m2', '2026-11-22T10:01:00Z')],
        has_newer: false,
      },
      'after=2026-11-22T10%3A01%3A00Z': { messages: [msg('m3', '2026-11-22T10:02:00Z')], has_newer: false },
    }
    let during = () => {}
    vi.mocked(api.apiFetch).mockImplementation(async (path: string) => {
      const page = pages[path.split('?')[1] ?? '']
      if (path.includes('after=')) during()
      return page ?? detail
    })
    const { result } = renderHook(() => useChat(JID, undefined, 'm1'))
    await waitFor(() => expect(result.current.status).toBe('ready'))
    const ids = () => result.current.messages.map((m) => m.id)
    const live = (id: string, iso: string) => emit({ name: 'message', data: { chat_jid: JID, message: msg(id, iso) } })
    act(() => live('m3', '2026-11-22T10:02:00Z'))
    expect(ids()).toEqual(['m1']) // it would leave a gap
    during = () => live('m3', '2026-11-22T10:02:00Z') // arrives while the page is on its way
    await act(() => result.current.loadNewer())
    expect(ids()).toEqual(['m1', 'm2'])
    expect(result.current.hasNewer).toBe(true)
    during = () => {}
    await act(() => result.current.loadNewer())
    expect(ids()).toEqual(['m1', 'm2', 'm3'])
    expect(result.current.hasNewer).toBe(false)
    act(() => live('m4', '2026-11-22T10:03:00Z'))
    expect(ids()).toEqual(['m1', 'm2', 'm3', 'm4'])
  })

  it('puts messages of one instant in order when a page brings some from before the window', async () => {
    const at = '2026-11-22T10:00:00Z'
    vi.mocked(api.apiFetch).mockImplementation(async (path: string) => {
      if (path.includes('around=')) return { messages: [msg('m2', at), msg('m3', at)], has_more: true, has_newer: true }
      if (path.includes('after=')) return { messages: ['m1', 'm2', 'm3', 'm4'].map((id) => msg(id, at)), has_newer: false }
      return detail
    })
    const { result } = renderHook(() => useChat(JID, undefined, 'm2'))
    await waitFor(() => expect(result.current.status).toBe('ready'))
    await act(() => result.current.loadNewer())
    expect(result.current.messages.map((m) => m.id)).toEqual(['m1', 'm2', 'm3', 'm4'])
  })

  it('trim lets go of the oldest messages of a long chat, which can be paged in again', async () => {
    const { result } = renderHook(() => useChat(JID))
    await act(async () => release())
    await waitFor(() => expect(result.current.status).toBe('ready'))
    const at = (i: number) => new Date(Date.UTC(2026, 10, 22, 12) + i * 1000).toISOString()
    act(() => {
      for (let i = 0; i < MAX_LOADED - 1; i++) emit({ name: 'message', data: { chat_jid: JID, message: msg(`x${i}`, at(i)) } })
    })
    act(() => result.current.trim())
    expect(result.current.messages).toHaveLength(MAX_LOADED) // not over the limit yet
    act(() => emit({ name: 'message', data: { chat_jid: JID, message: msg('last', at(MAX_LOADED)) } }))
    act(() => result.current.trim())
    expect(result.current.messages).toHaveLength(KEEP_LOADED)
    expect(result.current.messages.at(-1)?.id).toBe('last')
    expect(result.current.hasMore).toBe(true)
  })
})
