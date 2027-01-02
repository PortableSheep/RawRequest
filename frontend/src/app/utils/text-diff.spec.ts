import { DEFAULT_DIFF_LIMITS, diffBodies, diffText, normaliseJson, splitLines, type DiffLine, type TextDiff } from './text-diff';

const lines = (diff: TextDiff): DiffLine[] => diff.hunks.flatMap((hunk) => hunk.lines);
/** Compact form: " same", "-removed", "+added". */
const show = (diff: TextDiff): string[] =>
  lines(diff).map((line) => `${line.kind === 'added' ? '+' : line.kind === 'removed' ? '-' : ' '}${line.text}`);

/** Rebuilds both inputs from a diff, which only works if the diff is a valid edit script. */
function rebuild(diff: TextDiff): { before: string[]; after: string[] } {
  const all = lines(diff);
  return {
    before: all.filter((line) => line.kind !== 'added').map((line) => line.text),
    after: all.filter((line) => line.kind !== 'removed').map((line) => line.text),
  };
}

describe('splitLines', () => {
  it('has no lines for empty text', () => {
    expect(splitLines('')).toEqual([]);
  });

  it('treats a final line break as the end of the last line', () => {
    expect(splitLines('a\nb\n')).toEqual(['a', 'b']);
    expect(splitLines('a\nb')).toEqual(['a', 'b']);
  });

  it('keeps empty lines, including one made of only a line break', () => {
    expect(splitLines('\n')).toEqual(['']);
    expect(splitLines('a\n\nb')).toEqual(['a', '', 'b']);
  });

  it('reads CRLF as one line break', () => {
    expect(splitLines('a\r\nb\r\n')).toEqual(['a', 'b']);
  });
});

describe('diffText', () => {
  it('finds nothing in two empty texts', () => {
    expect(diffText('', '')).toEqual({ hunks: [], added: 0, removed: 0, identical: true, tooLarge: false, approximate: false, trailingNewline: 'same' });
  });

  it('reports everything as added when the old text is empty', () => {
    const diff = diffText('', 'a\nb');
    expect(show(diff)).toEqual(['+a', '+b']);
    expect(diff).toMatchObject({ added: 2, removed: 0, identical: false });
    expect(lines(diff).map((l) => [l.oldLine, l.newLine])).toEqual([[null, 1], [null, 2]]);
  });

  it('reports everything as removed when the new text is empty', () => {
    const diff = diffText('a\nb', '');
    expect(show(diff)).toEqual(['-a', '-b']);
    expect(diff).toMatchObject({ added: 0, removed: 2 });
    expect(lines(diff).map((l) => [l.oldLine, l.newLine])).toEqual([[1, null], [2, null]]);
  });

  it('returns one unchanged hunk for identical texts', () => {
    const diff = diffText('a\nb\nc', 'a\nb\nc');
    expect(diff.identical).toBe(true);
    expect(diff.hunks).toHaveLength(1);
    expect(diff.hunks[0].kind).toBe('unchanged');
    expect(show(diff)).toEqual([' a', ' b', ' c']);
    expect(diff.added + diff.removed).toBe(0);
  });

  it('lists removals before additions when every line changed', () => {
    const diff = diffText('a\nb\nc', 'x\ny');
    expect(show(diff)).toEqual(['-a', '-b', '-c', '+x', '+y']);
    expect(diff.hunks.map((h) => h.kind)).toEqual(['removed', 'added']);
    expect(diff).toMatchObject({ added: 2, removed: 3, approximate: false });
  });

  it('finds a change in the middle and numbers the lines on both sides', () => {
    const diff = diffText('a\nb\nc\nd', 'a\nB\nc\nd');
    expect(show(diff)).toEqual([' a', '-b', '+B', ' c', ' d']);
    expect(diff.hunks.map((h) => h.kind)).toEqual(['unchanged', 'removed', 'added', 'unchanged']);
    expect(lines(diff).map((l) => [l.oldLine, l.newLine])).toEqual([[1, 1], [2, null], [null, 2], [3, 3], [4, 4]]);
  });

  it('keeps line numbers right after an insertion and a deletion', () => {
    const diff = diffText('a\nb\nc\nd\ne', 'a\nnew\nb\nc\ne');
    expect(show(diff)).toEqual([' a', '+new', ' b', ' c', '-d', ' e']);
    expect(lines(diff).map((l) => [l.oldLine, l.newLine])).toEqual([[1, 1], [null, 2], [2, 3], [3, 4], [4, null], [5, 5]]);
  });

  it('finds the shortest edit rather than just any edit', () => {
    const diff = diffText('a\nb\nc\na\nb\nb\na', 'c\nb\na\nb\na\nc');
    expect(diff.added + diff.removed).toBe(5); // The example from Myers' paper.
    expect(rebuild(diff)).toEqual({ before: ['a', 'b', 'c', 'a', 'b', 'b', 'a'], after: ['c', 'b', 'a', 'b', 'a', 'c'] });
  });

  it('handles repeated lines', () => {
    const diff = diffText('x\nx\nx', 'x\nx');
    expect(diff).toMatchObject({ added: 0, removed: 1 });
    expect(rebuild(diff)).toEqual({ before: ['x', 'x', 'x'], after: ['x', 'x'] });
  });

  it('always produces an edit script that turns one text into the other', () => {
    let seed = 7;
    const random = (n: number) => (seed = (seed * 1103515245 + 12345) & 0x7fffffff) % n;
    for (let round = 0; round < 200; round++) {
      const make = () => Array.from({ length: random(30) }, () => 'line' + random(6));
      const a = make();
      const b = make();
      const diff = diffText(a.join('\n'), b.join('\n'));
      expect(rebuild(diff)).toEqual({ before: a, after: b });
      expect(diff.removed).toBe(lines(diff).filter((l) => l.kind === 'removed').length);
      expect(diff.added - diff.removed).toBe(b.length - a.length);
      // Numbers count up without gaps on each side.
      expect(lines(diff).filter((l) => l.oldLine !== null).map((l) => l.oldLine)).toEqual(a.map((_, i) => i + 1));
      expect(lines(diff).filter((l) => l.newLine !== null).map((l) => l.newLine)).toEqual(b.map((_, i) => i + 1));
      // No two neighbouring hunks are of the same kind.
      diff.hunks.forEach((hunk, i) => expect(hunk.kind).not.toBe(diff.hunks[i - 1]?.kind));
    }
  });

  describe('trailing line breaks', () => {
    it('reports one that was added, without calling any line changed', () => {
      const diff = diffText('a\nb', 'a\nb\n');
      expect(diff).toMatchObject({ identical: false, added: 0, removed: 0, trailingNewline: 'added' });
      expect(show(diff)).toEqual([' a', ' b']);
    });

    it('reports one that was removed', () => {
      expect(diffText('a\n', 'a')).toMatchObject({ identical: false, added: 0, removed: 0, trailingNewline: 'removed' });
    });

    it('does not mistake an extra empty line for a trailing line break', () => {
      const diff = diffText('a\n', 'a\n\n');
      expect(show(diff)).toEqual([' a', '+']);
      expect(diff.trailingNewline).toBe('same');
    });

    it('does not report CRLF against LF as changed lines', () => {
      expect(diffText('a\r\nb\r\n', 'a\nb\n')).toMatchObject({ identical: false, added: 0, removed: 0, trailingNewline: 'same' });
    });
  });

  describe('size guard', () => {
    it('does not diff text over the character limit', () => {
      const diff = diffText('a'.repeat(11), 'b', { maxChars: 10 });
      expect(diff).toMatchObject({ tooLarge: true, identical: false, hunks: [], added: 0, removed: 0 });
      expect(diffText('b', 'a'.repeat(11), { maxChars: 10 }).tooLarge).toBe(true);
      expect(diffText('a'.repeat(10), 'b', { maxChars: 10 }).tooLarge).toBe(false);
    });

    it('does not diff text over the line limit', () => {
      const many = Array.from({ length: 11 }, (_, i) => i).join('\n');
      expect(diffText(many, 'x', { maxLines: 10 })).toMatchObject({ tooLarge: true, hunks: [] });
      expect(diffText('x', many, { maxLines: 10 }).tooLarge).toBe(true);
    });

    it('still says whether oversized texts are identical', () => {
      const big = 'a'.repeat(50);
      expect(diffText(big, big, { maxChars: 10 })).toMatchObject({ tooLarge: true, identical: true });
      expect(diffText(big, big + 'b', { maxChars: 10 })).toMatchObject({ tooLarge: true, identical: false });
    });

    it('shows one block when more changed than an exact diff may cost', () => {
      const diff = diffText('same\na\nb\nc\nd\nend', 'same\nw\nx\ny\nz\nend', { maxEdits: 3 });
      expect(diff).toMatchObject({ approximate: true, tooLarge: false, added: 4, removed: 4 });
      expect(show(diff)).toEqual([' same', '-a', '-b', '-c', '-d', '+w', '+x', '+y', '+z', ' end']);
    });

    it('stays exact when the changes fit the limit', () => {
      expect(diffText('a\nb\nc', 'a\nx\nc', { maxEdits: 2 })).toMatchObject({ approximate: false, added: 1, removed: 1 });
    });

    it('gives up quickly on very different texts instead of freezing', () => {
      const a = Array.from({ length: 40_000 }, (_, i) => `old ${i}`).join('\n');
      const b = Array.from({ length: 40_000 }, (_, i) => `new ${i}`).join('\n');
      const started = performance.now();
      const diff = diffText(a, b);
      expect(performance.now() - started).toBeLessThan(2_000);
      expect(diff).toMatchObject({ approximate: true, added: 40_000, removed: 40_000 });
    });

    it('diffs a large text with few changes exactly', () => {
      const a = Array.from({ length: 40_000 }, (_, i) => `line ${i}`);
      const b = [...a];
      b[10] = 'changed';
      b.splice(30_000, 1);
      const started = performance.now();
      const diff = diffText(a.join('\n'), b.join('\n'));
      expect(performance.now() - started).toBeLessThan(2_000);
      expect(diff).toMatchObject({ approximate: false, added: 1, removed: 2 });
    });

    it('has limits that keep the worst case bounded', () => {
      expect(DEFAULT_DIFF_LIMITS.maxEdits).toBeLessThanOrEqual(5_000); // Memory grows with its square.
    });
  });
});

describe('normaliseJson', () => {
  it('sorts keys at every depth and indents by two spaces', () => {
    expect(normaliseJson('{"b":1,"a":{"d":[{"z":1,"y":2}],"c":null}}')).toBe(
      ['{', '  "a": {', '    "c": null,', '    "d": [', '      {', '        "y": 2,', '        "z": 1', '      }', '    ]', '  },', '  "b": 1', '}'].join('\n'));
  });

  it('gives the same text whatever the key order and whitespace', () => {
    const compact = '{"name":"Ada","tags":["x","y"],"n":1}';
    const spread = '{\n\t"n" : 1,\r\n  "tags" : [ "x" , "y" ],\n  "name":   "Ada"\n}\n';
    expect(normaliseJson(spread)).toBe(normaliseJson(compact));
  });

  it('keeps the order of array items', () => {
    expect(normaliseJson('[3,1,2]')).toBe('[\n  3,\n  1,\n  2\n]');
  });

  it('writes empty objects and arrays on one line', () => {
    expect(normaliseJson('{"a":{},"b":[ ]}')).toBe('{\n  "a": {},\n  "b": []\n}');
    expect(normaliseJson(' [] ')).toBe('[]');
  });

  it('keeps the digits of numbers too large for JavaScript', () => {
    const a = normaliseJson('{"id":9007199254740993}');
    const b = normaliseJson('{"id":9007199254740992}');
    expect(a).toContain('9007199254740993');
    expect(a).not.toBe(b);
  });

  it('spells a string one way whatever its escapes', () => {
    expect(normaliseJson('{"\\u0061":"caf\\u00e9 \\"x\\" \\\\ \\n"}')).toBe(normaliseJson('{"a":"café \\"x\\" \\\\ \\n"}'));
  });

  it('is not fooled by brackets, commas and quotes inside strings', () => {
    const json = '{"b":"} ] , : \\" {","a":"[{\\\\"}';
    expect(JSON.parse(normaliseJson(json)!)).toEqual(JSON.parse(json));
    expect(normaliseJson(json)!.indexOf('"a"')).toBeLessThan(normaliseJson(json)!.indexOf('"b"'));
  });

  it('keeps the meaning of any JSON it rewrites', () => {
    const value = { z: [1, -2.5e3, true, false, null, 'text', { k: [] }], a: { 'sp ace': '', '': 0, nested: [[{}]] } };
    expect(JSON.parse(normaliseJson(JSON.stringify(value))!)).toEqual(value);
    expect(JSON.parse(normaliseJson(JSON.stringify(value, null, 4))!)).toEqual(value);
  });

  it('returns null for anything that is not a JSON object or array', () => {
    for (const text of ['', 'hello', '<html></html>', '{"a":', '{a:1}', '[1,]', '"text"', '42', 'null']) {
      expect(normaliseJson(text)).toBeNull();
    }
  });

  it('returns null rather than failing on very deep nesting', () => {
    const deep = '['.repeat(200_000) + ']'.repeat(200_000);
    expect(() => normaliseJson(deep)).not.toThrow();
  });

  describe('ignore', () => {
    const json = '{"id":1,"meta":{"id":2,"requestId":"r","keep":true},"items":[{"id":3,"name":"x"}]}';

    it('leaves a named field out at every depth', () => {
      expect(JSON.parse(normaliseJson(json, { ignore: ['id'] })!)).toEqual({ meta: { requestId: 'r', keep: true }, items: [{ name: 'x' }] });
    });

    it('leaves a path out only where it matches from the top', () => {
      expect(JSON.parse(normaliseJson(json, { ignore: ['meta.id'] })!)).toEqual(
        { id: 1, meta: { requestId: 'r', keep: true }, items: [{ id: 3, name: 'x' }] });
    });

    it('steps through arrays when matching a path', () => {
      expect(JSON.parse(normaliseJson(json, { ignore: ['items.id'] })!).items).toEqual([{ name: 'x' }]);
    });

    it('ignores blank entries and names that do not occur', () => {
      expect(normaliseJson(json, { ignore: ['', '  ', 'nope'] })).toBe(normaliseJson(json));
    });
  });
});

describe('diffBodies', () => {
  it('sees no change when only key order and whitespace differ', () => {
    const diff = diffBodies('{"a":1,"b":[1,2]}', '{\n  "b": [1, 2],\n  "a": 1\n}');
    expect(diff).toMatchObject({ format: 'json', identical: true, rawIdentical: false, added: 0, removed: 0 });
  });

  it('shows only the value that changed in reordered JSON', () => {
    const diff = diffBodies('{"name":"Ada","age":36,"tags":["x"]}', '{"tags":["x"],"age":37,"name":"Ada"}');
    expect(show(diff)).toEqual([' {', '-  "age": 36,', '+  "age": 37,', '   "name": "Ada",', '   "tags": [', '     "x"', '   ]', ' }']);
  });

  it('shows an added and a removed key', () => {
    const diff = diffBodies('{"a":1,"gone":true}', '{"a":1,"new":true}');
    expect(show(diff).filter((l) => l[0] !== ' ')).toEqual(['-  "gone": true', '+  "new": true']);
  });

  it('hides a change in an ignored field', () => {
    const before = '{"id":"r-1","total":2}';
    const after = '{"id":"r-2","total":2}';
    expect(diffBodies(before, after).added).toBe(1);
    expect(diffBodies(before, after, { ignore: ['id'] })).toMatchObject({ added: 0, removed: 0, identical: true, rawIdentical: false });
  });

  it('diffs text that is not JSON as it is', () => {
    const diff = diffBodies('<p>one</p>\n<p>two</p>', '<p>one</p>\n<p>2</p>');
    expect(diff.format).toBe('text');
    expect(show(diff)).toEqual([' <p>one</p>', '-<p>two</p>', '+<p>2</p>']);
  });

  it('still formats the JSON side when the other side is not JSON', () => {
    const diff = diffBodies('Bad Gateway', '{"ok":true}');
    expect(diff.format).toBe('text');
    expect(show(diff)).toEqual(['-Bad Gateway', '+{', '+  "ok": true', '+}']);
  });

  it('treats invalid JSON as text', () => {
    expect(diffBodies('{"a":1', '{"a":1').format).toBe('text');
    expect(diffBodies('{"a":1', '{"a":1')).toMatchObject({ identical: true, rawIdentical: true });
  });

  it('marks identical bodies', () => {
    expect(diffBodies('', '')).toMatchObject({ identical: true, rawIdentical: true, hunks: [] });
    expect(diffBodies('{"a":1}', '{"a":1}')).toMatchObject({ identical: true, rawIdentical: true, format: 'json' });
  });

  it('does not parse or diff bodies over the size limit', () => {
    const big = JSON.stringify({ text: 'x'.repeat(100) });
    const diff = diffBodies(big, big.replace('x', 'y'), { limits: { maxChars: 50 } });
    expect(diff).toMatchObject({ tooLarge: true, format: 'text', rawIdentical: false, hunks: [] });
    expect(diffBodies(big, big, { limits: { maxChars: 50 } })).toMatchObject({ tooLarge: true, rawIdentical: true });
  });

  it('applies the line limit after normalising', () => {
    const one = JSON.stringify(Array.from({ length: 20 }, (_, i) => i));
    expect(diffBodies(one, one.replace('5', '6'), { limits: { maxLines: 10 } }).tooLarge).toBe(true);
  });
});
