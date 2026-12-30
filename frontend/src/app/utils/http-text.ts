/** Quotes a directive argument when it contains spaces or quotes. */
export function escapeDirectiveArg(value: string): string {
  if (value && !/[\s"'#]/.test(value)) return value;
  return value.includes('"') ? `'${value}'` : `"${value}"`;
}

/**
 * Where to insert a new request when the cursor is at `pos`: right there if
 * nothing but blank lines follows in the block, else after the block.
 */
export function requestInsertPosition(text: string, pos: number): number {
  const next = /^[ \t]*###/m.exec(text.slice(pos));
  const end = next ? pos + next.index : text.length;
  return text.slice(pos, end).trim() ? end : pos;
}

/** Surrounds a request block with the blank lines it needs at `pos`. */
export function padRequestBlock(text: string, pos: number, block: string): string {
  const before = text.slice(0, pos);
  const after = text.slice(pos);
  const lead = !before.trim() || /\n[ \t]*\n[ \t]*$/.test(before) ? '' : /\n[ \t]*$/.test(before) ? '\n' : '\n\n';
  const trail = !after.trim() ? '\n' : /^[ \t]*\n/.test(after) ? '\n' : '\n\n';
  return lead + block + trail;
}
