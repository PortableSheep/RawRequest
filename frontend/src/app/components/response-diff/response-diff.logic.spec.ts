import type { ResponsePreview } from '../../models/http.models';
import { diffText } from '../../utils/text-diff';
import {
  candidateLabel, collapseUnchanged, compareResponses, describeBody, diffHeaders, MAX_LINE_CHARS, parseIgnoreList, statusLabel, type DiffRow,
} from './response-diff.logic';

const response = (over: Partial<ResponsePreview> = {}): ResponsePreview =>
  ({ status: 200, statusText: '200 OK', headers: {}, body: '', responseTime: 10, ...over });

describe('diffHeaders', () => {
  it('lists added, removed and changed headers by name', () => {
    const diff = diffHeaders({ etag: 'a', 'x-old': '1', same: 's' }, { etag: 'b', 'x-new': '2', same: 's' });
    expect(diff.changes).toEqual([
      { name: 'etag', kind: 'changed', before: 'a', after: 'b' },
      { name: 'x-new', kind: 'added', before: null, after: '2' },
      { name: 'x-old', kind: 'removed', before: '1', after: null },
    ]);
    expect(diff.unchanged).toBe(1);
  });

  it('compares names without regard to case and shows the newer spelling', () => {
    const diff = diffHeaders({ 'Content-Type': 'text/html', ETag: 'a' }, { 'content-type': 'text/html', etag: 'b' });
    expect(diff.unchanged).toBe(1);
    expect(diff.changes).toEqual([{ name: 'etag', kind: 'changed', before: 'a', after: 'b' }]);
  });

  it('sets aside headers that change on every run', () => {
    const diff = diffHeaders({ Date: 'Mon', 'X-Request-Id': '1', etag: 'a' }, { Date: 'Tue', 'X-Request-Id': '2', 'CF-Ray': 'r', etag: 'b' });
    expect(diff.changes.map((c) => c.name)).toEqual(['etag']);
    expect(diff.volatile.map((c) => [c.name, c.kind])).toEqual([['CF-Ray', 'added'], ['Date', 'changed'], ['X-Request-Id', 'changed']]);
  });

  it('takes another list of headers to set aside', () => {
    expect(diffHeaders({ date: 'a', etag: 'x' }, { date: 'b', etag: 'y' }, ['ETag'])).toMatchObject({
      changes: [{ name: 'date' }], volatile: [{ name: 'etag' }],
    });
  });

  it('copes with missing headers', () => {
    expect(diffHeaders(undefined, null)).toEqual({ changes: [], volatile: [], unchanged: 0 });
    expect(diffHeaders(undefined, { a: '1' }).changes).toEqual([{ name: 'a', kind: 'added', before: null, after: '1' }]);
  });
});

describe('statusLabel', () => {
  it('does not repeat a code that the text already starts with', () => {
    expect(statusLabel({ status: 200, statusText: '200 OK' })).toBe('200 OK');
    expect(statusLabel({ status: 404, statusText: 'Not Found' })).toBe('404 Not Found');
    expect(statusLabel({ status: 204, statusText: '' })).toBe('204');
  });

  it('names a request that got no response', () => {
    expect(statusLabel({ status: 0, statusText: 'Request failed' })).toBe('Request failed');
    expect(statusLabel({ status: 0, statusText: '' })).toBe('Failed');
  });
});

describe('compareResponses', () => {
  it('reports a changed status with both labels', () => {
    const result = compareResponses(response(), response({ status: 500, statusText: '500 Internal Server Error', responseTime: 30, size: 4 }));
    expect(result.status).toEqual({ changed: true, before: '200 OK', after: '500 Internal Server Error' });
    expect(result.time).toEqual({ before: 10, after: 30 });
    expect(result.size).toEqual({ before: undefined, after: 4 });
  });

  it('reports an unchanged status', () => {
    expect(compareResponses(response(), response()).status.changed).toBe(false);
  });

  it('diffs JSON bodies after normalising them', () => {
    const result = compareResponses(response({ body: '{"a":1,"b":2}' }), response({ body: '{"b":3,"a":1}' }));
    expect(result.body).toMatchObject({ kind: 'text', diff: { format: 'json', added: 1, removed: 1 } });
  });

  it('passes the ignore list and the limits on', () => {
    const before = response({ body: '{"id":1,"a":1}' });
    const after = response({ body: '{"id":2,"a":1}' });
    expect(compareResponses(before, after, { ignore: ['id'] }).body).toMatchObject({ diff: { added: 0, removed: 0 } });
    expect(compareResponses(before, after, { limits: { maxChars: 5 } }).body).toMatchObject({ diff: { tooLarge: true } });
  });

  it('only tells whether binary bodies are equal', () => {
    const png = response({ isBinary: true, body: 'AAAA' });
    expect(compareResponses(png, response({ isBinary: true, body: 'AAAA' })).body).toEqual({ kind: 'binary', identical: true });
    expect(compareResponses(png, response({ isBinary: true, body: 'BBBB' })).body).toEqual({ kind: 'binary', identical: false });
    expect(compareResponses(png, response({ body: 'AAAA' })).body).toEqual({ kind: 'binary', identical: false });
  });

  it('copes with a missing body', () => {
    const result = compareResponses(response({ body: undefined as any }), response({ body: 'x' }));
    expect(result.body).toMatchObject({ kind: 'text', diff: { added: 1, removed: 0 } });
  });
});

describe('describeBody', () => {
  const body = (before: string, after: string, options = {}) => compareResponses(response({ body: before }), response({ body: after }), options).body;

  it('says when nothing changed', () => {
    expect(describeBody(body('{"a":1}', '{"a":1}'))).toBe('The bodies are identical.');
  });

  it('says when only the formatting of JSON changed', () => {
    expect(describeBody(body('{"a":1,"b":2}', '{ "b": 2, "a": 1 }'))).toBe('The data is the same: only key order or whitespace differs.');
  });

  it('mentions ignored fields when they may be the only difference', () => {
    expect(describeBody(body('{"id":1}', '{"id":2}', { ignore: ['id'] }), true)).toContain('ignored fields');
  });

  it('says when only line breaks changed', () => {
    expect(describeBody(body('a\nb', 'a\r\nb\n'))).toBe('Only line endings or a trailing line break differ.');
  });

  it('counts the changed lines', () => {
    expect(describeBody(body('a\nb\nc', 'a\nx\ny\nz'))).toBe('3 lines added, 2 removed.');
    expect(describeBody(body('a', 'a\nb'))).toBe('1 line added, 0 removed.');
  });

  it('says when the bodies are too large, but not when they are identical anyway', () => {
    const limits = { maxChars: 5 };
    expect(describeBody(body('a'.repeat(9), 'b'.repeat(9), { limits }))).toBe('The bodies differ, but they are too large to diff line by line.');
    expect(describeBody(body('a'.repeat(9), 'a'.repeat(9), { limits }))).toBe('The bodies are identical.');
  });

  it('says when the diff is not exact', () => {
    expect(describeBody(body('a\nb\nc', 'x\ny\nz', { limits: { maxEdits: 2 } }))).toContain('shown as one block');
  });

  it('describes binary bodies', () => {
    expect(describeBody({ kind: 'binary', identical: true })).toBe('The binary bodies are identical.');
    expect(describeBody({ kind: 'binary', identical: false })).toContain('cannot be shown');
  });
});

describe('collapseUnchanged', () => {
  const numbered = (count: number) => Array.from({ length: count }, (_, i) => `l${i + 1}`);
  const rowsFor = (before: string[], after: string[], expanded?: Set<number>, context?: number) =>
    collapseUnchanged(diffText(before.join('\n'), after.join('\n')).hunks, expanded, context);
  const show = (rows: DiffRow[]) => rows.map((row) => (row.type === 'fold' ? `fold ${row.count}` : `${row.line.kind[0]} ${row.text}`));

  it('keeps context around a change and folds the rest', () => {
    const before = numbered(20);
    const after = [...before];
    after[9] = 'changed';
    expect(show(rowsFor(before, after))).toEqual([
      'fold 6', 'u l7', 'u l8', 'u l9', 'r l10', 'a changed', 'u l11', 'u l12', 'u l13', 'fold 7',
    ]);
  });

  it('folds the middle between two changes, with context on both sides', () => {
    const before = numbered(20);
    const after = [...before];
    after[0] = 'first';
    after[19] = 'last';
    expect(show(rowsFor(before, after))).toEqual([
      'r l1', 'a first', 'u l2', 'u l3', 'u l4', 'fold 12', 'u l17', 'u l18', 'u l19', 'r l20', 'a last',
    ]);
  });

  it('shows a short gap instead of folding a single line', () => {
    const before = numbered(9);
    const after = [...before];
    after[0] = 'first';
    after[8] = 'last';
    expect(show(rowsFor(before, after)).some((row) => row.startsWith('fold'))).toBe(false);
    expect(rowsFor(before, after)).toHaveLength(11);
  });

  it('shows the lines of a fold that was opened, and leaves the others', () => {
    const before = numbered(20);
    const after = [...before];
    after[9] = 'changed';
    const rows = rowsFor(before, after, new Set([0]));
    expect(show(rows).slice(0, 3)).toEqual(['u l1', 'u l2', 'u l3']);
    expect(show(rows).at(-1)).toBe('fold 7');
    expect(rows).toHaveLength(9 + 2 + 3 + 1);
  });

  it('takes the number of context lines', () => {
    const before = numbered(10);
    const after = [...before];
    after[4] = 'changed';
    expect(show(rowsFor(before, after, new Set(), 0))).toEqual(['fold 4', 'r l5', 'a changed', 'fold 5']);
  });

  it('keeps line numbers on the rows', () => {
    const rows = rowsFor(['a', 'b'], ['a', 'c']);
    expect(rows.map((row) => row.type === 'line' && [row.line.oldLine, row.line.newLine])).toEqual([[1, 1], [2, null], [null, 2]]);
  });

  it('cuts very long lines short and says how much is missing', () => {
    const [row] = rowsFor([], ['x'.repeat(MAX_LINE_CHARS + 25)]);
    expect(row.type === 'line' && row.text.length).toBeLessThan(MAX_LINE_CHARS + 40);
    expect(row.type === 'line' && row.text).toContain('(25 more characters)');
    expect(row.type === 'line' && row.line.text.length).toBe(MAX_LINE_CHARS + 25);
  });

  it('has no rows for no hunks', () => {
    expect(collapseUnchanged([])).toEqual([]);
  });
});

describe('parseIgnoreList', () => {
  it('splits on commas and spaces, and drops blanks and repeats', () => {
    expect(parseIgnoreList(' id, meta.requestId  updatedAt,,id ')).toEqual(['id', 'meta.requestId', 'updatedAt']);
    expect(parseIgnoreList('')).toEqual([]);
  });

  it('accepts a path written from the root', () => {
    expect(parseIgnoreList('$.meta.id')).toEqual(['meta.id']);
  });
});

describe('candidateLabel', () => {
  const now = new Date(2026, 0, 2, 12, 0, 0);
  const candidate = (timestamp: Date | null) => ({ id: 'x', timestamp, request: { method: 'GET', url: 'u', headers: {} }, response: response({ status: 404, statusText: '404 Not Found' }) });

  it('calls the newest one the previous run', () => {
    const at = new Date(now.getTime() - 120_000);
    expect(candidateLabel(candidate(at), 0, now)).toBe(`Previous run · 2 min ago, ${at.toLocaleTimeString()} · 404 Not Found`);
  });

  it('counts back for older ones, and copes without a time', () => {
    expect(candidateLabel(candidate(null), 2, now)).toBe('3 runs back · 404 Not Found');
  });
});
