import type { FileTab } from '../models/http.models';
import { isFileDirty, normalizeFileTab } from './file-tab-utils';

describe('file-tab-utils', () => {
  it('uses filePath as id when present', () => {
    const tab = normalizeFileTab({
      id: 'temp',
      name: 'x',
      content: '',
      requests: [],
      environments: {},
      variables: {},
      responseData: {},
      groups: [],
      selectedEnv: '',
      filePath: '/tmp/test.http'
    } as FileTab);

    expect(tab.id).toBe('/tmp/test.http');
  });

  it('normalizes selectedEnv to first env if missing/invalid', () => {
    const tab = normalizeFileTab({
      id: 'a',
      name: 'x',
      content: '',
      requests: [],
      environments: { dev: {}, prod: {} } as any,
      variables: {},
      responseData: {},
      groups: [],
      selectedEnv: 'missing'
    } as FileTab);

    expect(tab.selectedEnv).toBeTruthy();
    expect(['dev', 'prod']).toContain(tab.selectedEnv as string);
  });

  it('trims displayName and converts empty to undefined', () => {
    const tab = normalizeFileTab({
      id: 'a',
      name: 'x',
      content: '',
      requests: [],
      environments: {},
      variables: {},
      responseData: {},
      groups: [],
      selectedEnv: '',
      displayName: '   '
    } as FileTab);

    expect(tab.displayName).toBeUndefined();
  });
});

describe('isFileDirty', () => {
  const base = { id: 'a', name: 'x', content: '', requests: [], environments: {}, variables: {}, responseData: {}, groups: [] } as any;

  it('is not dirty when content matches savedContent', () => {
    expect(isFileDirty({ ...base, content: 'GET /x', savedContent: 'GET /x' })).toBe(false);
  });

  it('is dirty when content differs from savedContent', () => {
    expect(isFileDirty({ ...base, content: 'GET /y', savedContent: 'GET /x' })).toBe(true);
  });

  it('is not dirty when savedContent is undefined', () => {
    expect(isFileDirty({ ...base, content: 'GET /x' })).toBe(false);
  });

  it('handles null/undefined files', () => {
    expect(isFileDirty(null)).toBe(false);
    expect(isFileDirty(undefined)).toBe(false);
  });
});
