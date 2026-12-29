import { useRef, useState, type FormEvent } from 'react'
import { createPoll } from '../api'
import { Icon } from './Icon'
import { useDialog } from './useDialog'

const MAX_OPTIONS = 12
const MAX_QUESTION = 255
const MAX_OPTION = 100

/** Create a poll. A new empty option appears as the last one is filled in. */
export function PollSheet({ jid, onClose }: { jid: string; onClose: () => void }) {
  const [question, setQuestion] = useState('')
  const [options, setOptions] = useState(['', ''])
  const [multi, setMulti] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const key = useRef<string | null>(null) // kept for a retry of the same poll, dropped when anything changes
  const dialog = useRef<HTMLDivElement>(null)
  useDialog(dialog, onClose)

  const filled = options.map((o) => o.trim()).filter(Boolean)
  const repeated = new Set(filled).size !== filled.length
  const ready = question.trim() !== '' && filled.length >= 2 && !repeated && !busy

  function changed() {
    key.current = null
    setError(null)
  }

  function setOption(index: number, text: string) {
    changed()
    setOptions((all) => {
      const next = all.map((o, i) => (i === index ? text : o))
      return next[next.length - 1].trim() && next.length < MAX_OPTIONS ? [...next, ''] : next
    })
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!ready) return
    setBusy(true)
    setError(null)
    key.current ??= crypto.randomUUID()
    const result = await createPoll(jid, { question: question.trim(), options: filled, multi }, key.current)
    if (result.ok) return onClose()
    setBusy(false)
    setError(result.error)
  }

  return (
    <div className="menu-wrap sheet-wrap">
      <button className="menu-backdrop" type="button" aria-label="Close" onClick={onClose} tabIndex={-1} />
      <div className="sheet" role="dialog" aria-modal="true" aria-label="Create poll" ref={dialog}>
        <header className="sheet-head">
          <h2>Create poll</h2>
          <button className="iconbtn" type="button" aria-label="Close" onClick={onClose}>
            <Icon name="close" size={20} />
          </button>
        </header>
        <form className="poll-form" onSubmit={(e) => void submit(e)}>
          <label className="sheet-field">
            <span>Question</span>
            <input
              value={question}
              maxLength={MAX_QUESTION}
              onChange={(e) => {
                changed()
                setQuestion(e.target.value)
              }}
            />
          </label>
          {options.map((option, i) => (
            <label className="sheet-field" key={i}>
              <span>Option {i + 1}</span>
              <input value={option} maxLength={MAX_OPTION} onChange={(e) => setOption(i, e.target.value)} />
            </label>
          ))}
          <label className="sheet-row">
            <span>Allow multiple answers</span>
            <input
              type="checkbox"
              role="switch"
              aria-label="Allow multiple answers"
              checked={multi}
              onChange={(e) => {
                changed()
                setMulti(e.target.checked)
              }}
            />
          </label>
          {repeated && <p role="alert">Two options are the same.</p>}
          {error && (
            <p className="form-error" role="alert">
              {error}
            </p>
          )}
          <button className="sheet-save" type="submit" disabled={!ready}>
            {busy ? 'Sending…' : 'Send poll'}
          </button>
        </form>
      </div>
    </div>
  )
}
