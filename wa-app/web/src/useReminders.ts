import { useCallback, useEffect, useState } from 'react'
import { fetchReminders } from './api'
import type { Reminder } from './api-types'
import { subscribeLive } from './live'

/** The reminders, soonest first; reloaded when one is made, removed or comes due. null until the first answer. */
export function useReminders() {
  const [reminders, setReminders] = useState<Reminder[] | null>(null)
  const [error, setError] = useState(false)
  const [attempt, setAttempt] = useState(0)
  const reload = useCallback(() => setAttempt((n) => n + 1), [])
  useEffect(() => {
    let live = true
    fetchReminders()
      .then((res) => {
        if (!live) return
        setReminders(res.reminders)
        setError(false)
      })
      .catch(() => live && setError(true))
    return () => {
      live = false
    }
  }, [attempt])
  useEffect(() => subscribeLive((event) => (event.name === 'reminder' || event.name === 'resync') && reload()), [reload])
  return { reminders, error, reload }
}
