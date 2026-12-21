// Cursor paging helpers the list screens share.

/**
 * items followed by the rows of more it does not already hold, by id: a row
 * can move between pages while the editor reads (an entry created or deleted
 * shifts the rest), and a second copy would be a duplicate React key.
 */
export function appendUnseen<T extends { id: string }>(items: readonly T[], more: readonly T[]): T[] {
  const seen = new Set(items.map((it) => it.id));
  const out = [...items];
  for (const it of more) {
    if (seen.has(it.id)) continue;
    seen.add(it.id);
    out.push(it);
  }
  return out;
}
