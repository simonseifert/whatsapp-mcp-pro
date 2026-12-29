import { useState } from 'react'
import type { SendResult } from '../api'
import type { PollView } from '../api-types'
import { Icon } from './Icon'

type Props = {
  poll: PollView
  /** Sends my whole answer (empty takes it back). Absent: the poll can only be read. */
  onVote?: (options: string[]) => Promise<SendResult>
}

/** Question, options with a bar sized by their share of the voters, and the voter count. Tapping an option votes. */
export function Poll({ poll, onVote }: Props) {
  const mine = poll.options.filter((o) => o.mine).map((o) => o.text)
  const mineKey = JSON.stringify(mine)
  // My tap shows at once. It counts only until the server reports a different answer of mine: then that one is right.
  const [tapped, setTapped] = useState<{ over: string; picked: string[] } | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const picked = tapped && tapped.over === mineKey ? tapped.picked : mine
  const total = poll.total - Number(mine.length > 0) + Number(picked.length > 0)
  const single = poll.max_choices === 1

  async function toggle(text: string) {
    if (!onVote || busy) return
    let next: string[]
    if (picked.includes(text)) next = picked.filter((p) => p !== text)
    else if (single) next = [text]
    else if (poll.max_choices && picked.length >= poll.max_choices) {
      setError(`You can pick up to ${poll.max_choices}`)
      return
    } else next = [...picked, text]
    const before = tapped
    setError(null)
    setBusy(true)
    setTapped({ over: mineKey, picked: next })
    const result = await onVote(next)
    setBusy(false)
    if (!result.ok) {
      setTapped(before)
      setError(result.error.replace(/^Not sent/, 'Not counted'))
    }
  }

  return (
    <div className="poll">
      <div className="pq" dir="auto">
        {poll.question}
      </div>
      {poll.options.map((option) => {
        const on = picked.includes(option.text)
        const votes = option.votes - Number(option.mine) + Number(on)
        const body = (
          <>
            <i style={{ width: `${total ? Math.round((votes / total) * 100) : 0}%` }} />
            {onVote && (
              <span className={`pmark${single ? ' one' : ''}`} aria-hidden="true">
                {on && <Icon name="check" size={14} />}
              </span>
            )}
            <span className="ptext" dir="auto">
              {option.text}
            </span>
            <span>{votes}</span>
          </>
        )
        return onVote ? (
          <button
            className="opt"
            type="button"
            key={option.text}
            aria-pressed={on}
            aria-label={`${option.text}, ${votes === 1 ? '1 vote' : `${votes} votes`}`}
            onClick={() => void toggle(option.text)}
          >
            {body}
          </button>
        ) : (
          <div className="opt" key={option.text}>
            {body}
          </div>
        )
      })}
      {poll.options.length > 0 && (
        <div className="v">
          {total === 0 ? 'No votes yet' : total === 1 ? '1 vote' : `${total} votes`}
          {onVote && !single && ' · pick one or more'}
        </div>
      )}
      {poll.options.length === 0 && <div className="v">Open WhatsApp on your phone to see the options</div>}
      {error && (
        <div className="v" role="alert">
          {error}
        </div>
      )}
    </div>
  )
}
