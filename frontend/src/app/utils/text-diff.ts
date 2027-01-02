/**
 * Line diff for comparing two response bodies, with no dependencies.
 *
 * `diffText` compares text as it is. `diffBodies` first rewrites JSON on both
 * sides with sorted keys and a 2-space indent, so key order and whitespace do
 * not show up as changes.
 */

export type DiffKind = 'unchanged' | 'added' | 'removed';

export interface DiffLine {
  kind: DiffKind;
  text: string;
  /** 1-based line in the old text; null for an added line. */
  oldLine: number | null;
  /** 1-based line in the new text; null for a removed line. */
  newLine: number | null;
}

/** A run of consecutive lines of one kind. */
export interface DiffHunk {
  kind: DiffKind;
  lines: DiffLine[];
}

export interface TextDiff {
  hunks: DiffHunk[];
  added: number;
  removed: number;
  /** The two texts are exactly equal. */
  identical: boolean;
  /** Over the size limit: nothing was diffed and `hunks` is empty. */
  tooLarge: boolean;
  /**
   * Too many changes for an exact diff: everything between the common start
   * and end is reported as removed and then added.
   */
  approximate: boolean;
  /** Whether the text ends with a line break on only one side. */
  trailingNewline: 'same' | 'added' | 'removed';
}

export interface DiffLimits {
  /** Longest text, in characters, that is diffed at all. Applies to each side. */
  maxChars: number;
  /** Most lines that are diffed at all. Applies to each side. */
  maxLines: number;
  /** Most added plus removed lines an exact diff may need. */
  maxEdits: number;
}

export const DEFAULT_DIFF_LIMITS: DiffLimits = { maxChars: 2_000_000, maxLines: 50_000, maxEdits: 2_000 };

/**
 * Lines of a text. A final line break ends the last line instead of starting
 * an empty one, and "\r\n" counts as one line break.
 */
export function splitLines(text: string): string[] {
  if (!text) return [];
  const lines = text.split(/\r?\n/);
  if (lines[lines.length - 1] === '') lines.pop();
  return lines;
}

export function diffText(before: string, after: string, limits: Partial<DiffLimits> = {}): TextDiff {
  const { maxChars, maxLines, maxEdits } = { ...DEFAULT_DIFF_LIMITS, ...limits };
  const identical = before === after;
  const result: TextDiff = {
    hunks: [], added: 0, removed: 0, identical, tooLarge: false, approximate: false,
    trailingNewline: trailingNewlineChange(before, after),
  };
  if (before.length > maxChars || after.length > maxChars) return { ...result, tooLarge: true };

  const a = splitLines(before);
  const b = splitLines(after);
  if (a.length > maxLines || b.length > maxLines) return { ...result, tooLarge: true };

  // Lines shared at the start and the end need no diffing.
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let endA = a.length;
  let endB = b.length;
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) { endA--; endB--; }

  let ops = start === endA && start === endB ? [] : myers(a, b, start, endA, endB, maxEdits);
  if (!ops) {
    result.approximate = true;
    ops = [...new Array<Op>(endA - start).fill(REMOVE), ...new Array<Op>(endB - start).fill(ADD)];
  }

  const lines: DiffLine[] = [];
  let x = 0;
  let y = 0;
  const same = () => lines.push({ kind: 'unchanged', text: b[y], oldLine: ++x, newLine: ++y });
  while (x < start) same();
  for (const op of removalsFirst(ops)) {
    if (op === KEEP) same();
    else if (op === REMOVE) lines.push({ kind: 'removed', text: a[x], oldLine: ++x, newLine: null });
    else lines.push({ kind: 'added', text: b[y], oldLine: null, newLine: ++y });
  }
  while (y < b.length) same();

  for (const line of lines) {
    if (line.kind === 'added') result.added++;
    else if (line.kind === 'removed') result.removed++;
    const last = result.hunks[result.hunks.length - 1];
    if (last?.kind === line.kind) last.lines.push(line);
    else result.hunks.push({ kind: line.kind, lines: [line] });
  }
  return result;
}

function trailingNewlineChange(before: string, after: string): TextDiff['trailingNewline'] {
  const had = before.endsWith('\n');
  const has = after.endsWith('\n');
  return had === has ? 'same' : has ? 'added' : 'removed';
}

const KEEP = 0;
const REMOVE = 1;
const ADD = 2;
type Op = typeof KEEP | typeof REMOVE | typeof ADD;

/** Within a changed block, lists what was removed before what was added. */
function removalsFirst(ops: Op[]): Op[] {
  const out: Op[] = [];
  let added = 0;
  const flush = () => { for (; added > 0; added--) out.push(ADD); };
  for (const op of ops) {
    if (op === ADD) { added++; continue; }
    if (op === KEEP) flush();
    out.push(op);
  }
  flush();
  return out;
}

/**
 * Myers' O(ND) shortest edit script between a[start..endA) and b[start..endB).
 * Returns null when it would take more than `maxEdits` edits: the memory it
 * needs grows with the square of that number.
 */
function myers(a: string[], b: string[], start: number, endA: number, endB: number, maxEdits: number): Op[] | null {
  const n = endA - start;
  const m = endB - start;
  if (n + m > maxEdits && Math.abs(n - m) > maxEdits) return null;

  // Comparing numbers is much faster than comparing long lines.
  const ids = new Map<string, number>();
  const idOf = (line: string): number => {
    let id = ids.get(line);
    if (id === undefined) ids.set(line, (id = ids.size));
    return id;
  };
  const left = new Int32Array(n);
  const right = new Int32Array(m);
  for (let i = 0; i < n; i++) left[i] = idOf(a[start + i]);
  for (let i = 0; i < m; i++) right[i] = idOf(b[start + i]);

  const limit = Math.min(n + m, maxEdits);
  const offset = limit + 1;
  const v = new Int32Array(2 * limit + 3);
  // trace[d] is v before round d, for diagonals -d-1..d+1.
  const trace: Int32Array[] = [];
  let found = -1;

  for (let d = 0; d <= limit && found < 0; d++) {
    trace.push(v.slice(offset - d - 1, offset + d + 2));
    for (let k = -d; k <= d; k += 2) {
      let x = k === -d || (k !== d && v[offset + k - 1] < v[offset + k + 1]) ? v[offset + k + 1] : v[offset + k - 1] + 1;
      let y = x - k;
      while (x < n && y < m && left[x] === right[y]) { x++; y++; }
      v[offset + k] = x;
      if (x >= n && y >= m) { found = d; break; }
    }
  }
  if (found < 0) return null;

  const ops: Op[] = [];
  let x = n;
  let y = m;
  for (let d = found; d >= 0; d--) {
    const snapshot = trace[d];
    const at = (k: number) => snapshot[k + d + 1];
    const k = x - y;
    const previousK = k === -d || (k !== d && at(k - 1) < at(k + 1)) ? k + 1 : k - 1;
    const previousX = at(previousK);
    const previousY = previousX - previousK;
    while (x > previousX && y > previousY) { ops.push(KEEP); x--; y--; }
    if (d > 0) ops.push(x === previousX ? ADD : REMOVE);
    x = previousX;
    y = previousY;
  }
  return ops.reverse();
}

// --- JSON ------------------------------------------------------------------

export interface NormaliseOptions {
  /**
   * Fields to leave out. A plain name ("id") matches that key at any depth; a
   * dotted path ("meta.requestId") matches from the top, with arrays skipped.
   */
  ignore?: readonly string[];
}

type JsonNode = string | { object: Array<{ key: string; name: string; value: JsonNode }> } | { array: JsonNode[] };

/**
 * JSON rewritten with sorted keys and a 2-space indent, or null when the text
 * is not a JSON object or array. Numbers keep the digits the server sent, so
 * values too large for a JavaScript number still compare correctly.
 */
export function normaliseJson(text: string, options: NormaliseOptions = {}): string | null {
  const trimmed = text.trim();
  if (!trimmed.startsWith('{') && !trimmed.startsWith('[')) return null;
  try {
    JSON.parse(trimmed); // Validates, so the reader below can assume well-formed input.
    const ignore = (options.ignore ?? []).map((entry) => entry.trim()).filter(Boolean);
    const out: string[] = [];
    write(readJson(trimmed, new Set(ignore.filter((e) => !e.includes('.'))), new Set(ignore.filter((e) => e.includes('.')))), 0, out);
    return out.join('');
  } catch {
    return null; // Not JSON, or nested too deeply to walk.
  }
}

function readJson(json: string, ignoredNames: Set<string>, ignoredPaths: Set<string>): JsonNode {
  let at = 0;
  const path: string[] = [];
  const skipSpace = () => {
    for (let c = json.charCodeAt(at); c === 32 || c === 9 || c === 10 || c === 13; c = json.charCodeAt(at)) at++;
  };

  const readString = (): string => {
    const from = at++;
    while (json[at] !== '"') at += json[at] === '\\' ? 2 : 1;
    return json.slice(from, ++at);
  };

  const readValue = (): JsonNode => {
    skipSpace();
    const char = json[at];
    if (char === '"') return JSON.stringify(JSON.parse(readString())); // One spelling per string, whatever its escapes.
    if (char === '{') {
      at++;
      const entries: Array<{ key: string; name: string; value: JsonNode }> = [];
      for (skipSpace(); json[at] !== '}'; skipSpace()) {
        if (json[at] === ',') { at++; continue; }
        skipSpace();
        const name = JSON.parse(readString()) as string;
        skipSpace();
        at++; // The colon.
        path.push(name);
        const value = readValue();
        if (!ignoredNames.has(name) && !ignoredPaths.has(path.join('.'))) entries.push({ key: JSON.stringify(name), name, value });
        path.pop();
      }
      at++;
      // Plain code-unit order: the same on every machine, unlike localeCompare.
      entries.sort((p, q) => (p.name < q.name ? -1 : p.name > q.name ? 1 : 0));
      return { object: entries };
    }
    if (char === '[') {
      at++;
      const items: JsonNode[] = [];
      for (skipSpace(); json[at] !== ']'; skipSpace()) {
        if (json[at] === ',') { at++; continue; }
        items.push(readValue());
      }
      at++;
      return { array: items };
    }
    const from = at;
    while (at < json.length && !/[\s,\]}]/.test(json[at])) at++;
    return json.slice(from, at); // A number, true, false or null, as sent.
  };

  return readValue();
}

function write(node: JsonNode, depth: number, out: string[]): void {
  if (typeof node === 'string') { out.push(node); return; }
  const items = 'object' in node ? node.object : node.array;
  const [open, close] = 'object' in node ? ['{', '}'] : ['[', ']'];
  if (!items.length) { out.push(open, close); return; }
  const indent = '  '.repeat(depth + 1);
  out.push(open);
  items.forEach((item, index) => {
    out.push(index ? ',\n' : '\n', indent);
    if (typeof item === 'object' && 'key' in item) {
      out.push(item.key, ': ');
      write(item.value, depth + 1, out);
    } else {
      write(item as JsonNode, depth + 1, out);
    }
  });
  out.push('\n', '  '.repeat(depth), close);
}

export interface BodyDiff extends TextDiff {
  /** 'json' when both sides were JSON and were normalised before diffing. */
  format: 'json' | 'text';
  /** The bodies are byte-for-byte equal, before any normalising. */
  rawIdentical: boolean;
}

/** Diff of two response bodies; JSON is normalised on each side first. */
export function diffBodies(before: string, after: string, options: NormaliseOptions & { limits?: Partial<DiffLimits> } = {}): BodyDiff {
  const { maxChars } = { ...DEFAULT_DIFF_LIMITS, ...options.limits };
  const rawIdentical = before === after;
  if (before.length > maxChars || after.length > maxChars) {
    return { ...diffText(before, after, options.limits), format: 'text', rawIdentical };
  }
  const oldJson = normaliseJson(before, options);
  const newJson = normaliseJson(after, options);
  return {
    ...diffText(oldJson ?? before, newJson ?? after, options.limits),
    format: oldJson !== null && newJson !== null ? 'json' : 'text',
    rawIdentical,
  };
}
