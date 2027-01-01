/** Undo send: a message waits this long before it goes out. Off by default, kept per device like the theme. */
export const UNDO_MS = 5000
const KEY = 'wa-undo-send'

export function readUndoSend(): boolean {
  try {
    return localStorage.getItem(KEY) === '1'
  } catch {
    return false // no storage: the default
  }
}

export function saveUndoSend(on: boolean): void {
  try {
    if (on) localStorage.setItem(KEY, '1')
    else localStorage.removeItem(KEY)
  } catch {
    // private mode: the switch cannot be kept
  }
}
