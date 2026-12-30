/** The colour of my own messages and the chat background: attributes on <html>, colours in styles/looks.css.
 *  Kept per device, like the theme. The first of each list is the default and sets no attribute. */
export const LOOKS = {
  me: {
    key: 'wa-me',
    label: 'My messages',
    options: [
      { value: 'blue', label: 'Blue' },
      { value: 'grey', label: 'Grey' },
      { value: 'amber', label: 'Amber' },
      { value: 'brown', label: 'Brown' },
    ],
  },
  back: {
    key: 'wa-back',
    label: 'Chat background',
    options: [
      { value: 'waves', label: 'Waves' },
      { value: 'dots', label: 'Dots' },
      { value: 'glow', label: 'Glow' },
      { value: 'plain', label: 'Plain' },
    ],
  },
} as const

export type LookKind = keyof typeof LOOKS

export function readLook(kind: LookKind): string {
  const { key, options } = LOOKS[kind]
  try {
    const stored = localStorage.getItem(key)
    if (options.some((o) => o.value === stored)) return stored!
  } catch {
    // no storage: the default
  }
  return options[0].value
}

export function applyLook(kind: LookKind, value = readLook(kind)): void {
  const root = document.documentElement
  if (value === LOOKS[kind].options[0].value) delete root.dataset[kind]
  else root.dataset[kind] = value
}

export function saveLook(kind: LookKind, value: string): void {
  try {
    localStorage.setItem(LOOKS[kind].key, value)
  } catch {
    // private mode: the choice lasts until reload
  }
  applyLook(kind, value)
}
