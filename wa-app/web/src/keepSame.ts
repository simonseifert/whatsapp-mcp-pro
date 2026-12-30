/**
 * A refetch answers with new objects even when nothing changed, and a memoized row redraws for a new object. This
 * hands back the old object for every entry whose content is the same, and the old array when all of them are.
 */
export function keepSame<T>(old: T[], next: T[], keyOf: (item: T) => string): T[] {
  if (old.length === 0) return next
  const known = new Map(old.map((item) => [keyOf(item), item]))
  const kept = next.map((item) => {
    const before = known.get(keyOf(item))
    return before !== undefined && (before === item || JSON.stringify(before) === JSON.stringify(item)) ? before : item
  })
  return kept.length === old.length && kept.every((item, i) => item === old[i]) ? old : kept
}
