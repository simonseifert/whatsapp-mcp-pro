import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { fetchChatInfo, mediaUrl } from '../api'
import type { ChatInfo, GroupMember } from '../api-types'
import { Avatar } from './Avatar'
import { Icon } from './Icon'
import { useDialog } from './useDialog'

/** Groups can have a thousand members: the first ones are enough until someone asks for the rest. */
const FIRST_MEMBERS = 12

function Member({ member, onOpen }: { member: GroupMember; onOpen: () => void }) {
  const body = (
    <>
      <Avatar name={member.name.replace(/^~/, '')} src={`/api/avatar/${encodeURIComponent(member.jid)}`} />
      <span className="info-who">
        <b dir="auto">{member.name}</b>
        {member.phone && member.phone !== member.name && <small>{member.phone}</small>}
      </span>
      {member.admin && <small>Admin</small>}
    </>
  )
  return (
    <li>
      {member.chat_jid ? (
        <Link className="info-member" to={`/chat/${encodeURIComponent(member.chat_jid)}`} onClick={onOpen}>
          {body}
        </Link>
      ) : (
        <div className="info-member">{body}</div>
      )}
    </li>
  )
}

/** Contact or group details: number, description, members and recent photos. Shows only; it changes nothing. */
export function ChatInfoSheet({
  jid,
  onClose,
  onPhoto,
}: {
  jid: string
  onClose: () => void
  onPhoto: (id: string) => void
}) {
  const [info, setInfo] = useState<ChatInfo | null>(null)
  const [failed, setFailed] = useState(false)
  const [all, setAll] = useState(false)
  const dialog = useRef<HTMLDivElement>(null)
  useDialog(dialog, onClose)

  useEffect(() => {
    let live = true
    fetchChatInfo(jid)
      .then((next) => live && setInfo(next))
      .catch(() => live && setFailed(true))
    return () => {
      live = false
    }
  }, [jid])

  const title = info?.group ? 'Group info' : info?.contact ? 'Contact info' : 'Info'
  const members = info?.group?.members
  return (
    <div className="menu-wrap sheet-wrap">
      <button className="menu-backdrop" type="button" aria-label="Close" onClick={onClose} tabIndex={-1} />
      <div className="sheet" role="dialog" aria-modal="true" aria-label={title} ref={dialog}>
        <header className="sheet-head">
          <h2>{title}</h2>
          <button className="iconbtn" type="button" aria-label="Close" onClick={onClose}>
            <Icon name="close" size={20} />
          </button>
        </header>
        {failed && <p role="alert">Couldn&apos;t load the details.</p>}
        {!info && !failed && <p>Loading…</p>}
        {info && (
          <>
            <div className="info-top">
              <Avatar name={info.chat.name} src={info.chat.avatar_url} kind={info.chat.kind} />
              <b dir="auto">{info.chat.name}</b>
              {info.contact?.phone && info.contact.phone !== info.chat.name && (
                <span className="info-phone">{info.contact.phone}</span>
              )}
              {info.contact?.push_name && info.contact.push_name !== info.chat.name && (
                <small dir="auto">~{info.contact.push_name}</small>
              )}
              {info.contact?.business && <small>Business account</small>}
              {members && <small>{members.length === 1 ? '1 member' : `${members.length} members`}</small>}
            </div>
            {info.group?.description && (
              <p className="info-text" dir="auto">
                {info.group.description}
              </p>
            )}
            {info.photos.length > 0 && (
              <section aria-label="Recent photos">
                <h3 className="info-h">Recent photos</h3>
                <div className="info-photos">
                  {info.photos.map((p, i) => (
                    <button key={p.id} type="button" aria-label={`Show photo ${i + 1} in the chat`} onClick={() => onPhoto(p.id)}>
                      <img src={mediaUrl(p.chat_jid, p.id, 'thumb')} alt="" loading="lazy" />
                    </button>
                  ))}
                </div>
              </section>
            )}
            {info.group?.left && <p>You&apos;re no longer in this group, or it was deleted.</p>}
            {info.group && members === null && !info.group.left && (
              <p role="alert">Couldn&apos;t load the members. Try again in a moment.</p>
            )}
            {members && members.length > 0 && (
              <section aria-label="Members">
                <h3 className="info-h">Members</h3>
                <ul className="info-members">
                  {(all ? members : members.slice(0, FIRST_MEMBERS)).map((m) => (
                    <Member key={m.jid} member={m} onOpen={onClose} />
                  ))}
                </ul>
                {!all && members.length > FIRST_MEMBERS && (
                  <button className="sheet-save info-all" type="button" onClick={() => setAll(true)}>
                    Show all {members.length}
                  </button>
                )}
              </section>
            )}
          </>
        )}
      </div>
    </div>
  )
}
