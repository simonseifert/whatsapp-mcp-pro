import { useRef, useState } from 'react'
import type { ChatStatePatch } from '../api'
import { Icon } from './Icon'
import { useDialog } from './useDialog'

export type ChatMenuState = { pinned: boolean; muted: boolean; archived: boolean; marked_unread: boolean }

const MUTE_CHOICES = [
  { label: '8 hours', value: '8h' },
  { label: '1 week', value: '1w' },
  { label: 'Always', value: 'forever' },
] as const

/** The chat menu (header kebab, or a long press on a list row): remind, pin, mute, archive, mark unread, and in a chat search, lists and AI drafts. */
export function ChatMenu({
  state,
  onChange,
  onInfo,
  onAi,
  onSummary,
  onSearch,
  onDate,
  onLists,
  onPoll,
  onRemind,
  onNoReply,
  onClose,
}: {
  state?: ChatMenuState
  onChange?: (patch: ChatStatePatch) => void
  onInfo?: () => void
  onAi?: () => void
  onSummary?: () => void
  onSearch?: () => void
  onDate?: () => void
  onLists?: () => void
  onPoll?: () => void
  onRemind?: () => void
  /** Only for a chat that waits for my answer. */
  onNoReply?: () => void
  onClose: () => void
}) {
  const dialog = useRef<HTMLDivElement>(null)
  const [muting, setMuting] = useState(false)
  useDialog(dialog, onClose)
  const change = (patch: ChatStatePatch) => () => onChange?.(patch)
  return (
    <div className="menu-wrap menu-wrap-top-right">
      <button className="menu-backdrop" type="button" aria-label="Close menu" onClick={onClose} tabIndex={-1} />
      <div className="menu" role="dialog" aria-modal="true" aria-label="Chat actions" ref={dialog}>
        {muting ? (
          <>
            {MUTE_CHOICES.map((choice) => (
              <button key={choice.value} className="menu-item" type="button" onClick={change({ mute: choice.value })}>
                {choice.label}
              </button>
            ))}
            <button className="menu-item" type="button" onClick={() => setMuting(false)}>
              <Icon name="back" size={20} />
              Back
            </button>
          </>
        ) : (
          <>
            {onNoReply && (
              <button className="menu-item" type="button" onClick={onNoReply}>
                <Icon name="check" size={20} />
                No reply needed
              </button>
            )}
            {onInfo && (
              <button className="menu-item" type="button" onClick={onInfo}>
                <Icon name="person" size={20} />
                Info
              </button>
            )}
            {onSummary && (
              <button className="menu-item" type="button" onClick={onSummary}>
                <Icon name="sparkle" size={20} />
                Catch me up
              </button>
            )}
            {onAi && (
              <button className="menu-item" type="button" onClick={onAi}>
                <Icon name="sparkle" size={20} />
                AI drafts
              </button>
            )}
            {onRemind && (
              <button className="menu-item" type="button" onClick={onRemind}>
                <Icon name="bell" size={20} />
                Remind me
              </button>
            )}
            {onSearch && (
              <button className="menu-item" type="button" onClick={onSearch}>
                <Icon name="search" size={20} />
                Search
              </button>
            )}
            {onDate && (
              <button className="menu-item" type="button" onClick={onDate}>
                <Icon name="calendar" size={20} />
                Go to date
              </button>
            )}
            {onPoll && (
              <button className="menu-item" type="button" onClick={onPoll}>
                <Icon name="poll" size={20} />
                Create poll
              </button>
            )}
            {onLists && (
              <button className="menu-item" type="button" onClick={onLists}>
                <Icon name="list" size={20} />
                Add to list
              </button>
            )}
            {state && onChange && (
              <>
                <button className="menu-item" type="button" onClick={change({ pin: !state.pinned })}>
                  <Icon name="pin" size={20} />
                  {state.pinned ? 'Unpin chat' : 'Pin chat'}
                </button>
                {state.muted ? (
                  <button className="menu-item" type="button" onClick={change({ mute: false })}>
                    <Icon name="bellOff" size={20} />
                    Unmute notifications
                  </button>
                ) : (
                  <button className="menu-item" type="button" onClick={() => setMuting(true)}>
                    <Icon name="bellOff" size={20} />
                    Mute notifications
                  </button>
                )}
                <button className="menu-item" type="button" onClick={change({ archive: !state.archived })}>
                  <Icon name="archive" size={20} />
                  {state.archived ? 'Unarchive chat' : 'Archive chat'}
                </button>
                <button className="menu-item" type="button" onClick={change({ unread: !state.marked_unread })}>
                  <Icon name="chats" size={20} />
                  {state.marked_unread ? 'Mark as read' : 'Mark as unread'}
                </button>
              </>
            )}
          </>
        )}
      </div>
    </div>
  )
}
