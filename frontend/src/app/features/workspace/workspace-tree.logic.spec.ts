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

  it('uses the requests of open tabs', () => {
    const live = withOpenTabs(files, [{ filePath: '/w/health.http', requests: [{ method: 'get', url: '/up', headers: {} }] }, { requests: [] }]);
    expect(live[2].requests).toEqual([{ index: 0, name: '', method: 'GET', url: '/up', group: '' }]);
    expect(live[0]).toBe(files[0]);
  });
});
