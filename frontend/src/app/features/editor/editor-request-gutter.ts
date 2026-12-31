import { BlockInfo, EditorView, GutterMarker, ViewUpdate, gutter } from '@codemirror/view';
import type { Extension } from '@codemirror/state';
import { computeRequestBlockIndex } from './editor-request-indexer.logic';

class CompositeGutterMarker extends GutterMarker {
  constructor(
    private hasDepends: boolean, 
    private hasLoad: boolean, 
    private requestIndex: number,
    private onExecute: (index: number) => void
  ) {
    super();
  }

  override toDOM() {
    const wrap = document.createElement('div');
    wrap.style.display = 'flex';
    wrap.style.flexDirection = 'row';
    wrap.style.alignItems = 'center';
    wrap.style.justifyContent = 'center';
    wrap.style.gap = '2px';
    wrap.style.lineHeight = '1';

    // 1. Play Button
    const playBtn = document.createElement('button');
    playBtn.type = 'button';
    playBtn.dataset['requestIndex'] = String(this.requestIndex);
    
    playBtn.className = 'gutter-play-btn';
    playBtn.title = 'Run Request';
    playBtn.innerHTML = `
      <svg viewBox="0 0 24 24" width="14" height="14" fill="currentColor" aria-hidden="true" focusable="false">
        <path d="M8 5v14l11-7z" />
      </svg>
    `;
    playBtn.onmousedown = e => e.preventDefault();
    playBtn.onclick = e => {
      e.preventDefault();
      e.stopPropagation();
      this.onExecute(this.requestIndex);
    };
    wrap.appendChild(playBtn);

    // 2. Chained Icon
    if (this.hasDepends) {
      const icon = document.createElement('span');
      icon.innerHTML = `
        <svg viewBox="0 0 24 24" width="12" height="12" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">
          <path d="M10 13a5 5 0 0 1 0-7l1.5-1.5a5 5 0 0 1 7 7L17 13" />
          <path d="M14 11a5 5 0 0 1 0 7L12.5 19.5a5 5 0 0 1-7-7L7 11" />
        </svg>
      `;
      icon.className = 'gutter-chain-icon';
      icon.title = 'Chained request';
      wrap.appendChild(icon);
    }

    // 3. Load Test Icon
    if (this.hasLoad) {
      const icon = document.createElement('span');
      icon.innerHTML = `
        <svg viewBox="0 0 24 24" width="12" height="12" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">
          <path d="M13 2L3 14h9l-1 8 10-12h-9l1-8z" />
        </svg>
      `;
      icon.className = 'gutter-lightning-icon';
      icon.title = 'Load test';
      wrap.appendChild(icon);
    }

    return wrap;
  }
}

export function createRequestGutter(onExecute: (index: number) => void): Extension {
  return gutter({
    class: 'cm-gutter-play',
    lineMarker: (view: EditorView, line: BlockInfo) => {
      const block = computeRequestBlockIndex(view.state.doc).find((b) => b.line === line.from);
      return block && !block.isMock
        ? new CompositeGutterMarker(block.hasDepends, block.hasLoad, block.index, onExecute)
        : null;
    },
    lineMarkerChange: (update: ViewUpdate) => update.docChanged || update.viewportChanged
  });
}
