import { useEffect, useState } from 'react'
import { Route, Routes, useLocation, useMatch } from 'react-router'
import { setOpenChat } from '../live'
import { resetResync, resyncPush } from '../push'
import { TabBar } from '../components/TabBar'
import { UpdateRow } from '../components/UpdateRow'
import { Chat } from './Chat'
import { ChatList } from './ChatList'
import { Calls } from './Calls'
import { Channels } from './Channels'
import { Communities } from './Communities'
import { Reminders } from './Reminders'
import { Starred } from './Starred'
import { Search } from './Search'
import { Settings } from './Settings'

/** Phone: one pane (list, then chat) above the tab bar. From 900 px: the list on the left, the open chat on the right. */
const SLIDE_MS = 280
const WIDE = '(min-width: 900px)'

/** The open chat's jid, kept for the length of the slide-out after the URL has left it, so the pane does not go blank. */
function useLeavingJid(jid: string | undefined): string | undefined {
  const [leaving, setLeaving] = useState<string>()
  const [last, setLast] = useState(jid)
  if (jid !== last) {
    setLast(jid)
    // Phones only: on desktop there is no slide, so the old chat goes at once.
    setLeaving(jid === undefined && !window.matchMedia(WIDE).matches ? last : undefined)
  }
  useEffect(() => {
    if (leaving === undefined) return
    const id = window.setTimeout(() => setLeaving(undefined), SLIDE_MS)
    return () => window.clearTimeout(id)
  }, [leaving])
  return leaving
}

/** Where the list pane is. Opening a chat changes the URL, but the list stays on the tab it was opened from. */
function useListLocation() {
  const location = useLocation()
  const [list, setList] = useState(() => (inChat(location.pathname) ? { ...location, pathname: '/', search: '' } : location))
  if (!inChat(location.pathname) && location !== list) setList(location)
  return list
}
const inChat = (path: string) => path.startsWith('/chat/')

export function AppShell({ onLogout }: { onLogout: (everywhere: boolean) => void }) {
  const jid = useMatch('/chat/:jid')?.params.jid
  const leaving = useLeavingJid(jid)
  const list = useListLocation()
  const shown = jid ?? leaving
  // Only the route's chat counts as open, not the one sliding out. The open Chat reports its own canonical jid (the
  // route may carry an LID); here only "no chat" is reported.
  useEffect(() => {
    if (!jid) setOpenChat(null)
  }, [jid])
  useEffect(() => {
    void resyncPush()
    return resetResync // logout unmounts the shell: the next login resyncs again
  }, [])
  useEffect(() => () => setOpenChat(null), []) // unmount only: switching A to B reports B, never a null in between
  return (
    <main className={jid ? 'shell has-chat' : 'shell'}>
      <section className="pane-list" aria-label="Navigation">
        <UpdateRow banner />
        <Routes location={list}>
          <Route path="/" element={<ChatList openJid={jid} />} />
          <Route path="/search" element={<Search />} />
          <Route path="/reminders" element={<Reminders />} />
          <Route path="/starred" element={<Starred />} />
          <Route path="/archived" element={<ChatList archived openJid={jid} />} />
          <Route path="/channels" element={<Channels openJid={jid} />} />
          <Route path="/communities" element={<Communities openJid={jid} />} />
          <Route path="/calls" element={<Calls />} />
          <Route path="/settings" element={<Settings onLogout={onLogout} />} />
          <Route path="*" element={<ChatList openJid={jid} />} />
        </Routes>
        <TabBar pathname={list.pathname} />
      </section>
      <section className="pane-detail" aria-label="Chat">
        {shown ? <Chat key={shown} jid={shown} active={jid !== undefined} backTo={list.pathname + list.search} /> : <p className="select-chat">Select a chat</p>}
      </section>
    </main>
  )
}
