import { useEffect, useRef, useState } from 'react'
import { translateMessage } from '../api'
import { Icon } from './Icon'
import { RichText } from './RichText'

/** Same codes as the server's `translate.LANGUAGES`. */
export const LANGUAGES: [string, string][] = [
  ['hr', 'Croatian'],
  ['en', 'English'],
  ['de', 'German'],
  ['it', 'Italian'],
  ['sl', 'Slovenian'],
  ['sr', 'Serbian'],
  ['fr', 'French'],
  ['es', 'Spanish'],
  ['pt', 'Portuguese'],
  ['nl', 'Dutch'],
  ['pl', 'Polish'],
  ['uk', 'Ukrainian'],
]
const KEY = 'wa-translate-to'

/** The language picked last, else the browser's own, else English. */
function preferred(): string {
  const known = (code: string | null | undefined) => LANGUAGES.some(([c]) => c === code)
  try {
    const stored = localStorage.getItem(KEY)
    if (stored && known(stored)) return stored
  } catch {
    // no storage: fall through
  }
  const own = navigator.language?.slice(0, 2).toLowerCase()
  return known(own) ? own : 'en'
}

// Kept while the page is open, so a bubble that scrolls out and back does not ask the AI again.
const made = new Map<string, Promise<string | null>>()

function ask(chat: string, id: string, text: string, to: string): Promise<string | null> {
  const key = JSON.stringify([chat, id, to, text])
  const known = made.get(key)
  if (known) return known
  const promise = translateMessage(chat, id, to)
  made.set(key, promise)
  promise.catch(() => made.delete(key))
  return promise
}

type State = { key: string; text?: string | null; error?: string }

/** A message in another language, under its own text. */
export function Translation({ chat, id, text }: { chat: string; id: string; text: string }) {
  const [to, setTo] = useState(preferred)
  const [attempt, setAttempt] = useState(0)
  const [state, setState] = useState<State>({ key: '' })
  const box = useRef<HTMLDivElement>(null)
  const key = `${to}/${attempt}`
  const done = state.key === key

  useEffect(() => {
    let current = true
    ask(chat, id, text, to).then(
      (result) => current && setState({ key, text: result }),
      (err: unknown) =>
        current && setState({ key, error: err instanceof Error && err.message ? err.message : "Couldn't translate this" }),
    )
    return () => {
      current = false
    }
  }, [chat, id, text, to, key])
  useEffect(() => {
    box.current?.scrollIntoView?.({ block: 'nearest' }) // braces: Chrome returns a promise, which is no cleanup
  }, [done])

  return (
    <div className="translation" ref={box} aria-busy={!done}>
      <span className="tolang">
        <select
          aria-label="Translate to"
          value={to}
          onChange={(e) => {
            setTo(e.target.value)
            try {
              localStorage.setItem(KEY, e.target.value)
            } catch {
              // no storage: the choice lasts as long as this bubble
            }
          }}
        >
          {LANGUAGES.map(([code, label]) => (
            <option key={code} value={code}>
              {label}
            </option>
          ))}
        </select>
        <Icon name="down" size={16} />
      </span>
      {!done && <p role="status">Translating…</p>}
      {done && state.error && (
        <p role="alert">
          {state.error}{' '}
          <button className="button-text" type="button" onClick={() => setAttempt((n) => n + 1)}>
            Try again
          </button>
        </p>
      )}
      {done && !state.error && (state.text ? <RichText text={state.text} /> : <p>Already in this language</p>)}
    </div>
  )
}
