export type ReminderChoice = { label: string; at: Date }

const HOUR_MS = 60 * 60 * 1000
const MORNING = 9
const EVENING = 19

/** The day `days` from `now` at a full hour, by the calendar: right across a clock change too. */
const dayAt = (now: Date, days: number, hour: number) => new Date(now.getFullYear(), now.getMonth(), now.getDate() + days, hour)

/** Ready times in the viewer's local time. "This evening" goes once it is nearly here, "Next Monday" when that is tomorrow. */
export function reminderChoices(now: Date): ReminderChoice[] {
  const toMonday = (8 - now.getDay()) % 7 || 7
  return [
    { label: 'In 1 hour', at: new Date(now.getTime() + HOUR_MS) },
    { label: 'In 3 hours', at: new Date(now.getTime() + 3 * HOUR_MS) },
    ...(now.getHours() < EVENING - 1 ? [{ label: 'This evening', at: dayAt(now, 0, EVENING) }] : []),
    { label: 'Tomorrow morning', at: dayAt(now, 1, MORNING) },
    ...(toMonday > 1 ? [{ label: 'Next Monday', at: dayAt(now, toMonday, MORNING) }] : []),
  ]
}

const two = (n: number) => String(n).padStart(2, '0')

/** The value a datetime-local input takes for a moment, in local time. */
export function localInput(d: Date): string {
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}T${two(d.getHours())}:${two(d.getMinutes())}`
}
