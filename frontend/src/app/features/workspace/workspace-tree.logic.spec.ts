import { treeRows, withOpenTabs, type TreeFile } from './workspace-tree.logic';

const request = (index: number, name: string) => ({ index, name, method: 'GET', url: `https://x.test/${index}`, group: '' });
const files: TreeFile[] = [
  { path: '/w/api/users/list.http', name: 'api/users/list.http', requests: [request(0, 'All users'), request(1, 'One user')] },
  { path: '/w/api/login.rest', name: 'api/login.rest', requests: [request(0, '')] },
  { path: '/w/health.http', name: 'health.http', requests: [] },
];
const labels = (toggled: string[] = [], query = '') => treeRows(files, new Set(toggled), query).map((r) => '  '.repeat(r.depth) + r.label);

describe('workspace tree', () => {
  it('shows folders open and files closed', () => {
    expect(labels()).toEqual(['api', '  users', '    list', '  login', 'health']);
  });

  it('closes folders and opens files', () => {
    expect(labels(['api/'])).toEqual(['api', 'health']);
    expect(labels(['api/users/', '/w/api/login.rest'])).toEqual(['api', '  users', '  login', '    https://x.test/0', 'health']);
  });

  it('filters by request or file and opens what matches', () => {
    expect(labels(['api/'], 'one USER')).toEqual(['api', '  users', '    list', '      One user']);
    expect(labels([], 'health')).toEqual(['health']);
    expect(labels([], 'nothing')).toEqual([]);
  });

  it('shows empty folders, sorted with the others, unless a filter is on', () => {
    const extras = { folders: ['api', 'api/users', 'Drafts', 'api/empty/deep'] };
    const names = (query = '') => treeRows(files, new Set(), query, extras).map((r) => '  '.repeat(r.depth) + r.label);
    expect(names()).toEqual(['api', '  empty', '    deep', '  users', '    list', '  login', 'Drafts', 'health']);
    expect(names('health')).toEqual(['health']);
    const closed = treeRows(files, new Set(['api/']), '', extras).map((r) => r.label);
    expect(closed).toEqual(['api', 'Drafts', 'health']);
  });

  it('gives folders their path and files their name and git status', () => {
    const rows = treeRows(files, new Set(), '', { git: { 'api/users/list.http': 'modified', 'health.http': 'untracked', 'gone.http': 'deleted' } });
    expect(rows.flatMap((r) => (r.kind === 'folder' ? [r.folder] : []))).toEqual(['api', 'api/users']);
    expect(rows.flatMap((r) => (r.kind === 'file' ? [[r.name, r.git]] : []))).toEqual([
      ['api/users/list.http', 'modified'], ['api/login.rest', undefined], ['health.http', 'untracked'],
    ]);
  });

  it('uses the requests of open tabs', () => {
    const live = withOpenTabs(files, [{ filePath: '/w/health.http', requests: [{ method: 'get', url: '/up', headers: {} }] }, { requests: [] }]);
    expect(live[2].requests).toEqual([{ index: 0, name: '', method: 'GET', url: '/up', group: '' }]);
    expect(live[0]).toBe(files[0]);
  });
});
