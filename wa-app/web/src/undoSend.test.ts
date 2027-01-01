import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from './api'
import { getBox, releaseAll, resetOutbox, sendFile, sendText, undoSend } from './outbox'
import { readUndoSend, saveUndoSend, UNDO_MS } from './undoSend'

const JID = 'a@s.whatsapp.net'
const OTHER = 'b@s.whatsapp.net'

describe('undo send', () => {
  let send: ReturnType<typeof vi.spyOn>
  beforeEach(() => {
    vi.useFakeTimers()
    resetOutbox()
    saveUndoSend(true)
    send = vi.spyOn(api, 'sendMessage').mockResolvedValue({ ok: true, message_id: 'SRV1' })
  })
  afterEach(() => {
    resetOutbox()
    localStorage.clear()
    vi.restoreAllMocks()
    vi.useRealTimers()
  })
  const texts = () => send.mock.calls.map((c: unknown[]) => c[1])

  it('is off by default, and then a message goes out at once', () => {
    localStorage.clear()
    expect(readUndoSend()).toBe(false)
    void sendText(JID, 'Bok', null)
    expect(texts()).toEqual(['Bok'])
  })

  it('holds the message for the whole wait, then sends it once', async () => {
    void sendText(JID, 'Bok', null)
    expect(getBox(JID).pending).toMatchObject([{ text: 'Bok', status: 'held' }])
    await vi.advanceTimersByTimeAsync(UNDO_MS - 1)
    expect(send).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1)
    expect(texts()).toEqual(['Bok'])
    expect(getBox(JID).pending).toMatchObject([{ status: 'sent', messageId: 'SRV1' }])
    await vi.advanceTimersByTimeAsync(UNDO_MS * 2)
    expect(send).toHaveBeenCalledTimes(1)
  })

  it('an undone message never leaves, and comes back with its reply', async () => {
    const quote = { id: 'Q1', sender_name: 'Ana', preview: 'hej' }
    void sendText(JID, 'Bok', quote, 7)
    const key = getBox(JID).pending[0].key
    expect(undoSend(JID, key)).toMatchObject({ text: 'Bok', replyTo: quote, draftId: 7 })
    expect(getBox(JID).pending).toEqual([])
    expect(undoSend(JID, key)).toBeNull()
    await vi.advanceTimersByTimeAsync(UNDO_MS * 2)
    await releaseAll()
    expect(send).not.toHaveBeenCalled()
  })

  it('cannot be undone once it is on its way', async () => {
    void sendText(JID, 'Bok', null)
    const key = getBox(JID).pending[0].key
    await vi.advanceTimersByTimeAsync(UNDO_MS)
    expect(undoSend(JID, key)).toBeNull()
    expect(getBox(JID).pending).toHaveLength(1)
  })

  it('the next message in the chat sends the one before it, another chat does not', () => {
    void sendText(JID, 'one', null)
    void sendText(OTHER, 'elsewhere', null)
    expect(send).not.toHaveBeenCalled()
    void sendText(JID, 'two', null)
    expect(texts()).toEqual(['one'])
    expect(getBox(JID).pending.map((p) => p.status)).toEqual(['sending', 'held'])
  })

  it('leaving the app sends what waits at once, in a request that outlives the page', async () => {
    void sendText(JID, 'Bok', null)
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    document.dispatchEvent(new Event('visibilitychange'))
    window.dispatchEvent(new Event('pagehide'))
    await vi.advanceTimersByTimeAsync(UNDO_MS * 2)
    expect(send).toHaveBeenCalledTimes(1)
    expect(send.mock.calls[0][6]).toBe(true)
  })

  it('asks before the page closes on a file that has not gone out, and starts it', async () => {
    const leave = () => {
      const event = new Event('beforeunload', { cancelable: true })
      window.dispatchEvent(event)
      return event.defaultPrevented
    }
    let answer: (r: api.SendResult) => void = () => undefined
    const media = vi.spyOn(api, 'sendMedia').mockReturnValue(new Promise((r) => (answer = r)))
    void sendText(JID, 'Bok', null)
    expect(leave()).toBe(false) // a text outlives the page by itself
    void sendFile(OTHER, new File(['x'], 'a.pdf'), '', null)
    expect(leave()).toBe(true)
    expect(media).toHaveBeenCalledTimes(1)
    expect(leave()).toBe(true) // still uploading
    answer({ ok: true, message_id: 'F1' })
    await vi.advanceTimersByTimeAsync(0)
    expect(leave()).toBe(false)
    expect(media).toHaveBeenCalledTimes(1)
  })

  it('holds a file too', async () => {
    const media = vi.spyOn(api, 'sendMedia').mockResolvedValue({ ok: true, message_id: 'F1' })
    const file = new File(['x'], 'a.pdf')
    void sendFile(JID, file, 'cap', null)
    expect(undoSend(JID, getBox(JID).pending[0].key)).toMatchObject({ text: 'cap', upload: { file } })
    void sendFile(JID, file, 'cap', null)
    expect(media).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(UNDO_MS)
    expect(media).toHaveBeenCalledTimes(1)
  })
})
