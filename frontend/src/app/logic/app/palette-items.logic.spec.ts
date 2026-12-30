import type { FileTab } from '../../models/http.models';
import { buildPaletteItems, type PaletteSources } from './palette-items.logic';

const tab = (id: string, over: Partial<FileTab> = {}): FileTab => ({
  id, name: `${id}.http`, content: '', requests: [], environments: {}, variables: {}, responseData: {}, groups: [], ...over,
});

describe('buildPaletteItems', () => {
  const calls: unknown[] = [];
  const sources: PaletteSources = {
    tabs: [
      tab('a', {
        filePath: '/w/a.http',
        environments: { dev: {}, prod: {} },
        requests: [{ method: 'GET', url: '/mock', isMock: true, headers: {} }, { method: 'post', url: 'https://x.test', name: 'Create', group: 'Users', headers: {} }],
      }),
      tab('b'),
    ],
    currentIndex: 0,
    currentEnv: 'dev',
    folderFiles: [
      { path: '/w/a.http', name: 'a.http', requests: [{ index: 1, name: 'Create', method: 'POST', url: '', group: '' }] },
      { path: '/w/sub/c.http', name: 'sub/c.http', requests: [{ index: 0, name: '', method: 'GET', url: 'https://c.test', group: '' }] },
    ],
    commands: [{ title: 'Save', run: () => calls.push('save'), hint: '⌘+S' }],
    goTo: (...a) => calls.push(['goTo', ...a]),
    openRequest: (...a) => calls.push(['openRequest', ...a]),
    openTab: (i) => calls.push(['openTab', i]),
    openPath: (p) => calls.push(['openPath', p]),
    setEnv: (e) => calls.push(['setEnv', e]),
  };

  it('lists each thing once, the current file first', () => {
    const items = buildPaletteItems(sources);
    expect(items.map((i) => `${i.kind}: ${i.title}`)).toEqual([
      'request: Create', 'environment: Use prod', 'command: Save', 'file: b.http', 'file: sub/c.http', 'request: https://c.test',
    ]);
    expect(items[0]).toMatchObject({ method: 'POST', detail: 'Users · https://x.test' });
    expect(new Set(items.map((i) => i.id)).size).toBe(items.length);
  });

  it('runs or opens the right thing', () => {
    const items = buildPaletteItems(sources);
    items[0].run();
    items[0].open!();
    items.slice(1).forEach((i) => i.run());
    expect(calls).toEqual([
      ['goTo', 1, true], ['goTo', 1, false], ['setEnv', 'prod'], 'save', ['openTab', 1], ['openPath', '/w/sub/c.http'],
      ['openRequest', { path: '/w/sub/c.http', index: 0 }, true],
    ]);
  });
});
