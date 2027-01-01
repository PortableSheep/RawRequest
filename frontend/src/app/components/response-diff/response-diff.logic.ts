import type { ResponsePreview } from '../../models/http.models';
import { describeAge, type CompareCandidate } from '../../logic/history/history-compare.logic';
import { diffBodies, type BodyDiff, type DiffHunk, type DiffLimits, type DiffLine } from '../../utils/text-diff';

/**
 * Response headers that differ on every run and say nothing about the
 * response itself. Their changes are counted but hidden unless asked for.
 */
export const VOLATILE_HEADERS: readonly string[] = [
  'date', 'age', 'expires', 'server-timing', 'x-runtime', 'x-response-time', 'x-timer',
  'x-request-id', 'request-id', 'x-correlation-id', 'x-trace-id', 'traceparent', 'tracestate',
  'x-amzn-requestid', 'x-amzn-trace-id', 'x-amz-request-id', 'x-amz-id-2', 'x-amz-cf-id',
  'cf-ray', 'x-vercel-id', 'fly-request-id', 'x-github-request-id', 'x-envoy-upstream-service-time',
  'x-ratelimit-remaining', 'x-ratelimit-reset', 'ratelimit-remaining', 'ratelimit-reset', 'ratelimit',
];

export interface HeaderChange {
  /** Name as the newer response spelled it, or the older one for a removed header. */
  name: string;
  kind: 'added' | 'removed' | 'changed';
  before: string | null;
  after: string | null;
}

export interface HeaderDiff {
  changes: HeaderChange[];
  /** Changes to headers that always change; hidden by default. */
  volatile: HeaderChange[];
  unchanged: number;
}

type Headers = Record<string, string> | null | undefined;

/** Changes between two sets of headers. Names are compared without regard to case. */
export function diffHeaders(before: Headers, after: Headers, volatile: readonly string[] = VOLATILE_HEADERS): HeaderDiff {
  const lower = (headers: Headers) => new Map(Object.entries(headers ?? {}).map(([name, value]) => [name.toLowerCase(), { name, value: String(value ?? '') }]));
  const old = lower(before);
  const now = lower(after);
  const skip = new Set(volatile.map((name) => name.toLowerCase()));
  const result: HeaderDiff = { changes: [], volatile: [], unchanged: 0 };

  for (const key of [...new Set([...old.keys(), ...now.keys()])].sort()) {
    const was = old.get(key);
    const is = now.get(key);
    if (was && is && was.value === is.value) { result.unchanged++; continue; }
    const change: HeaderChange = {
      name: (is ?? was)!.name,
      kind: !was ? 'added' : !is ? 'removed' : 'changed',
      before: was?.value ?? null,
      after: is?.value ?? null,
    };
    (skip.has(key) ? result.volatile : result.changes).push(change);
  }
  return result;
}

/** "200 OK"; Go's status text already starts with the code. */
export function statusLabel(response: Pick<ResponsePreview, 'status' | 'statusText'>): string {
  const { status, statusText = '' } = response;
  if (!status) return statusText || 'Failed';
  return statusText.startsWith(String(status)) ? statusText : `${status} ${statusText}`.trim();
}

export type BodyComparison =
  | { kind: 'text'; diff: BodyDiff }
  /** At least one side is binary, so only equality can be told. */
  | { kind: 'binary'; identical: boolean };

export interface ResponseComparison {
  status: { changed: boolean; before: string; after: string };
  time: { before: number; after: number };
  size: { before: number | undefined; after: number | undefined };
  headers: HeaderDiff;
  body: BodyComparison;
}

export function compareResponses(
  before: ResponsePreview,
  after: ResponsePreview,
  options: { ignore?: readonly string[]; limits?: Partial<DiffLimits> } = {}
): ResponseComparison {
  const oldBody = before.body ?? '';
  const newBody = after.body ?? '';
  return {
    status: { changed: before.status !== after.status, before: statusLabel(before), after: statusLabel(after) },
    time: { before: before.responseTime, after: after.responseTime },
    size: { before: before.size, after: after.size },
    headers: diffHeaders(before.headers, after.headers),
    body: before.isBinary || after.isBinary
      ? { kind: 'binary', identical: !!before.isBinary === !!after.isBinary && oldBody === newBody }
      : { kind: 'text', diff: diffBodies(oldBody, newBody, options) },
  };
}

/** One sentence about the body, shown above the changed lines. */
export function describeBody(body: BodyComparison, ignoring = false): string {
  if (body.kind === 'binary') {
    return body.identical ? 'The binary bodies are identical.' : 'The bodies differ. A binary body cannot be shown as lines.';
  }
  const { diff } = body;
  if (diff.rawIdentical) return 'The bodies are identical.';
  if (diff.tooLarge) return 'The bodies differ, but they are too large to diff line by line.';
  if (diff.added + diff.removed === 0) {
    if (diff.format === 'json') {
      return ignoring
        ? 'Nothing else changed: only ignored fields, key order or whitespace differ.'
        : 'The data is the same: only key order or whitespace differs.';
    }
    return 'Only line endings or a trailing line break differ.';
  }
  const count = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`;
  const summary = `${count(diff.added, 'line')} added, ${diff.removed} removed`;
  return diff.approximate
    ? `${summary}. Too much changed to match lines up exactly, so the changed part is shown as one block.`
    : `${summary}.`;
}

/** Longest line shown in full; a minified body can be one line of megabytes. */
export const MAX_LINE_CHARS = 2_000;

export type DiffRow =
  | { type: 'line'; line: DiffLine; text: string }
  /** Unchanged lines that are hidden until asked for. `id` is the hunk's index. */
  | { type: 'fold'; id: number; count: number };

function lineRow(line: DiffLine): DiffRow {
  const extra = line.text.length - MAX_LINE_CHARS;
  return { type: 'line', line, text: extra > 0 ? `${line.text.slice(0, MAX_LINE_CHARS)}… (${extra} more characters)` : line.text };
}

/**
 * Rows to show for a diff: every changed line, `context` unchanged lines
 * around each change, and a fold in place of the rest. Folds in `expanded`
 * show their lines.
 */
export function collapseUnchanged(hunks: readonly DiffHunk[], expanded: ReadonlySet<number> = new Set(), context = 3): DiffRow[] {
  const rows: DiffRow[] = [];
  hunks.forEach((hunk, index) => {
    const lines = hunk.lines;
    if (hunk.kind !== 'unchanged' || expanded.has(index)) {
      for (const line of lines) rows.push(lineRow(line));
      return;
    }
    // Context is only kept next to a change: after one above, before one below.
    const head = index > 0 ? Math.min(context, lines.length) : 0;
    const tail = index < hunks.length - 1 ? Math.min(context, lines.length - head) : 0;
    const hidden = lines.length - head - tail;
    if (hidden < 2) {
      for (const line of lines) rows.push(lineRow(line));
      return;
    }
    for (const line of lines.slice(0, head)) rows.push(lineRow(line));
    rows.push({ type: 'fold', id: index, count: hidden });
    for (const line of lines.slice(lines.length - tail)) rows.push(lineRow(line));
  });
  return rows;
}

/** Field names from the "ignore" box: separated by commas or spaces. */
export function parseIgnoreList(text: string): string[] {
  return [...new Set(text.split(/[\s,]+/).map((name) => name.replace(/^\$\./, '').trim()).filter(Boolean))];
}

/** Text for a run in the list of runs to compare with. */
export function candidateLabel(candidate: CompareCandidate, index: number, now: Date = new Date()): string {
  const which = index === 0 ? 'Previous run' : `${index + 1} runs back`;
  const when = candidate.timestamp ? `${describeAge(candidate.timestamp, now)}, ${candidate.timestamp.toLocaleTimeString()}` : '';
  return [which, when, statusLabel(candidate.response)].filter(Boolean).join(' · ');
}
