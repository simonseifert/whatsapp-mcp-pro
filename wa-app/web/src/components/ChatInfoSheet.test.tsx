import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ChatInfoSheet } from './ChatInfoSheet'

const chat = { jid: 'g@g.us', name: 'Ekipa', kind: 'group', avatar_url: '/a' }
const member = (i: number, extra = {}) => ({
  jid: `${i}@lid`, name: `Osoba ${i}`, phone: null, admin: false, me: false, chat_jid: null, ...extra,
})

function open(body: unknown, status = 200) {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(body), { status })))
  const onPhoto = vi.fn()
  const onClose = vi.fn()
  render(
    <MemoryRouter>
      <ChatInfoSheet jid="g@g.us" onClose={onClose} onPhoto={onPhoto} />
    </MemoryRouter>,
  )
  return { onPhoto, onClose }
}

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('ChatInfoSheet', () => {
  it('shows a group with its description, admins and the rest of the members on request', async () => {
    const members = [
      member(0, { name: 'You', me: true, admin: true }),
      member(1, { chat_jid: '385910000001@s.whatsapp.net' }),
      ...Array.from({ length: 13 }, (_, i) => member(i + 2)),
    ]
    const { onClose } = open({ chat, photos: [], contact: null, group: { description: 'Subotom', members, left: false } })
    expect(await screen.findByRole('dialog', { name: 'Group info' })).toBeTruthy()
    expect(screen.getByText('Subotom')).toBeTruthy()
    expect(screen.getByText('15 members')).toBeTruthy()
    expect(screen.getAllByText('Admin')).toHaveLength(1)
    expect(screen.getAllByRole('listitem')).toHaveLength(12)
    fireEvent.click(screen.getByRole('button', { name: 'Show all 15' }))
    expect(screen.getAllByRole('listitem')).toHaveLength(15)
    const links = screen.getAllByRole('link') // only a member with a chat can be opened
    expect(links.map((l) => l.getAttribute('href'))).toEqual(['/chat/385910000001%40s.whatsapp.net'])
    fireEvent.click(links[0])
    expect(onClose).toHaveBeenCalled()
  })

  it('says so when the members cannot be loaded, and still shows the photos', async () => {
    const { onPhoto } = open({
      chat, photos: [{ id: 'E05', chat_jid: 'g@g.us' }], contact: null, group: { description: null, members: null, left: false },
    })
    expect((await screen.findByRole('alert')).textContent).toContain("Couldn't load the members")
    fireEvent.click(screen.getByRole('button', { name: 'Show photo 1 in the chat' }))
    expect(onPhoto).toHaveBeenCalledWith('E05')
  })

  it('says when I left the group instead of offering another try', async () => {
    open({ chat, photos: [], contact: null, group: { description: null, members: null, left: true } })
    expect(await screen.findByText("You're no longer in this group, or it was deleted.")).toBeTruthy()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('shows a contact with the number', async () => {
    open({
      chat: { ...chat, name: 'Ana', kind: 'private' }, photos: [], group: null,
      contact: { phone: '+385910000001', push_name: 'Anci', business: false },
    })
    expect(await screen.findByRole('dialog', { name: 'Contact info' })).toBeTruthy()
    expect(screen.getByText('+385910000001')).toBeTruthy()
    expect(screen.getByText('~Anci')).toBeTruthy()
  })

  it('reports a failed load', async () => {
    open({ error: 'x' }, 503)
    expect((await screen.findByRole('alert')).textContent).toContain("Couldn't load the details")
  })
})
