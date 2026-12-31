import { EditorState } from '@codemirror/state';
import { EditorView } from '@codemirror/view';
import { basicSetup } from 'codemirror';
import { createEditorKeymap } from './editor-keymap';

describe('createEditorKeymap', () => {
  it('runs the request on Mod-Enter instead of inserting a blank line', () => {
    const onExecuteRequest = vi.fn();
    const doc = 'GET https://x.test';
    // Same order as in the editor: basicSetup binds Mod-Enter too.
    const view = new EditorView({
      parent: document.body,
      state: EditorState.create({ doc, extensions: [basicSetup, createEditorKeymap({ getRequestIndexAtPos: () => 0, onExecuteRequest })] }),
    });
    for (const modifier of [{ ctrlKey: true }, { metaKey: true }]) {
      view.contentDOM.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', keyCode: 13, bubbles: true, cancelable: true, ...modifier } as KeyboardEventInit));
    }
    expect(onExecuteRequest).toHaveBeenCalledWith(0);
    expect(view.state.doc.toString().trim()).toBe(doc);
    view.destroy();
  });
});
