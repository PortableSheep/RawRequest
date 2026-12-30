export type PaletteKind = 'request' | 'file' | 'environment' | 'command';

export interface PaletteItem {
  id: string;
  kind: PaletteKind;
  title: string;
  /** URL of a request, folder of a file, and so on. */
  detail?: string;
  method?: string;
  /** Keyboard shortcut. */
  hint?: string;
  /** Enter, or the play button of a request. */
  run: () => void;
  /** Click, when that differs from Enter. */
  open?: () => void;
}

export const KIND_LABELS: Record<PaletteKind, string> = { request: 'Request', file: 'File', environment: 'Environment', command: 'Command' };

const MAX_RESULTS = 100;

/** Score of `query` as a subsequence of `text`, or null if it is not one. */
export function fuzzyScore(text: string, query: string): number | null {
  const haystack = text.toLowerCase();
  const needle = query.toLowerCase();
  const exact = haystack.indexOf(needle);
  if (exact >= 0) return needle.length * 4 + (exact === 0 || /[\s/\-_.]/.test(text[exact - 1]) ? 10 : 0);
  let score = 0;
  let from = 0;
  let previous = -2;
  for (const c of needle) {
    if (c === ' ') continue;
    const at = haystack.indexOf(c, from);
    if (at < 0) return null;
    score += 1 + (at === previous + 1 ? 2 : 0) + (at === 0 || /[\s/\-_.]/.test(text[at - 1]) ? 3 : 0);
    previous = at;
    from = at + 1;
  }
  return score;
}

/** Best matches first; a leading ">" only searches commands. */
export function searchPalette(items: PaletteItem[], query: string): PaletteItem[] {
  let text = query.trim();
  let pool = items;
  if (text.startsWith('>')) {
    text = text.slice(1).trim();
    pool = items.filter((i) => i.kind === 'command');
  }
  if (!text) return pool.slice(0, MAX_RESULTS);
  const scored: Array<{ item: PaletteItem; score: number }> = [];
  for (const item of pool) {
    const title = fuzzyScore(item.title, text);
    const all = fuzzyScore(`${item.method ?? ''} ${item.title} ${item.detail ?? ''}`, text);
    const score = Math.max(title === null ? -1 : title * 2, all ?? -1);
    if (score >= 0) scored.push({ item, score });
  }
  return scored.sort((a, b) => b.score - a.score).slice(0, MAX_RESULTS).map((s) => s.item);
}
