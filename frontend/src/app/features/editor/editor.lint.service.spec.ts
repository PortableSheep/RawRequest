import { Text } from '@codemirror/state';
import { describe, expect, it } from 'vitest';
import { toEditorDiagnostics } from './editor.lint';

const doc = Text.of(['GTE https://example.com', '  hello', '', '@name x']);
const d = (over: object) => ({ line: 1, column: 1, endLine: 1, endColumn: 4, severity: 'error' as const, code: 'unknown-method', message: 'm', ...over });

describe('toEditorDiagnostics', () => {
  it('turns 1-based lines and columns into offsets', () => {
    expect(toEditorDiagnostics(doc, [d({})])).toEqual([{ from: 0, to: 3, severity: 'error', message: 'm' }]);
    const second = toEditorDiagnostics(doc, [d({ line: 2, column: 3, endLine: 2, endColumn: 8, severity: 'warning' })])[0];
    expect(doc.sliceString(second.from, second.to)).toBe('hello');
    expect(second.severity).toBe('warning');
  });

  it('never points outside the document', () => {
    const [far] = toEditorDiagnostics(doc, [d({ line: 4, column: 90, endLine: 9, endColumn: 400 })]);
    expect(far.from).toBeLessThanOrEqual(doc.length);
    expect(far.to).toBeLessThanOrEqual(doc.length);
    expect(toEditorDiagnostics(doc, [d({ line: 0 }), d({ line: 99 })])).toEqual([]);
  });

  it('marks the whole line when the range is empty', () => {
    const [empty] = toEditorDiagnostics(doc, [d({ line: 4, column: 1, endLine: 4, endColumn: 1 })]);
    expect(doc.sliceString(empty.from, empty.to)).toBe('@name x');
  });

  it('leaves out what the editor reports itself and tolerates no answer', () => {
    expect(toEditorDiagnostics(doc, [d({ code: 'load-unknown-key' })])).toEqual([]);
    expect(toEditorDiagnostics(doc, null)).toEqual([]);
  });
});
