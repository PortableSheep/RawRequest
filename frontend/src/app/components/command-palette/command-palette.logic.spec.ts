import { fuzzyScore, searchPalette, type PaletteItem } from './command-palette.logic';

const item = (over: Partial<PaletteItem>): PaletteItem => ({ id: over.title ?? 'x', kind: 'request', title: 'x', run: () => {}, ...over });

describe('command palette search', () => {
  const items = [
    item({ title: 'List users', method: 'GET', detail: 'https://x.test/users' }),
    item({ title: 'Create user', method: 'POST', detail: 'https://x.test/users' }),
    item({ title: 'Save', kind: 'command' }),
    item({ title: 'Use staging', kind: 'environment' }),
  ];
  const titles = (query: string) => searchPalette(items, query).map((i) => i.title);

  it('keeps the given order without a query', () => {
    expect(titles('  ')).toEqual(items.map((i) => i.title));
  });

  it('matches title, method and detail', () => {
    expect(titles('post')).toEqual(['Create user']);
    expect(titles('stag')).toEqual(['Use staging']);
    expect(titles('x.test')).toHaveLength(2);
    expect(titles('zzz')).toEqual([]);
  });

  it('prefers whole words over scattered letters', () => {
    expect(fuzzyScore('List users', 'user')!).toBeGreaterThan(fuzzyScore('undo selected rows', 'user') ?? -1);
    expect(titles('list')[0]).toBe('List users');
  });

  it('only searches commands after ">"', () => {
    expect(titles('>')).toEqual(['Save']);
    expect(titles('> us')).toEqual([]);
  });

  it('limits how much is shown', () => {
    expect(searchPalette(Array.from({ length: 500 }, (_, i) => item({ id: `${i}` })), '')).toHaveLength(100);
  });
});
