import { EditorState } from '@codemirror/state';
import { EditorView, lineNumbers } from '@codemirror/view';
import { createRequestGutter } from './editor-request-gutter';

// jsdom has no layout engine; give CodeMirror minimal rect APIs so measure() works.
const fakeRect = { top: 0, left: 0, right: 100, bottom: 20, width: 100, height: 20, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
const fakeRectList = { length: 1, item: () => fakeRect, [Symbol.iterator]: [fakeRect][Symbol.iterator] } as unknown as DOMRectList;

beforeAll(() => {
  (Range.prototype as any).getClientRects = () => fakeRectList;
  (Range.prototype as any).getBoundingClientRect = () => fakeRect;
  (Element.prototype as any).getClientRects = () => fakeRectList;
});

const DOC = [
  '### Request One',
  'GET https://example.com/one',
  '',
  '### Request Two',
  'POST https://example.com/two',
  '',
  '### Request Three',
  'DELETE https://example.com/three',
].join('\n');

function makeView(extra: any[] = [lineNumbers()]) {
  const state = EditorState.create({
    doc: DOC,
    extensions: [
      ...extra,
      createRequestGutter(() => {}),
    ],
  });
  const view = new EditorView({ state, parent: document.body });
  view.measure();
  return view;
}

function playButtons(): number {
  return document.body.querySelectorAll('.gutter-play-btn').length;
}

describe('createRequestGutter', () => {
  afterEach(() => {
    document.body.innerHTML = '';
  });

  it('renders a play button per request', () => {
    const view = makeView();
    expect(playButtons()).toBe(3);
    view.destroy();
  });

  it('regression: play buttons survive edits above them (stale block-index race)', () => {
    const view = makeView();
    expect(playButtons()).toBe(3);

    // Backspace on the separator line above request two, twice. The gutter must
    // follow the current document, never positions from before the edit.
    for (let i = 0; i < 2; i++) {
      const l = view.state.doc.line(4);
      view.dispatch({ changes: { from: l.to - 1, to: l.to, insert: '' } });
      view.measure();
      expect(playButtons()).toBe(3);
    }

    // Inserting a line inside request one must not hide the buttons below it.
    const getLine = view.state.doc.line(2);
    view.dispatch({ changes: { from: getLine.to, insert: '\nX-Test: 1' } });
    view.measure();
    expect(playButtons()).toBe(3);

    view.destroy();
  });

  it('regression: typing a new request at the end shows its play button immediately', () => {
    const view = makeView();
    let pos = view.state.doc.length;
    for (const ch of '\n\n### Request Four\nGET https://example.com/four') {
      view.dispatch({ changes: { from: pos, to: pos, insert: ch }, selection: { anchor: pos + 1 } });
      pos++;
      view.measure();
    }
    expect(playButtons()).toBe(4);
    view.destroy();
  });
});
