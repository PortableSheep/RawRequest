import type { FileTab } from '../../models/http.models';
import { gitMarker, joinFolder, menuItems, menuPosition, parentFolder, retargetTabs, stemLength, trashMessage } from './workspace-files.logic';

const tab = (over: Partial<FileTab>): FileTab => ({
  id: over.filePath ?? 'untitled-1', name: 'a.http', content: 'GET /a', savedContent: 'GET /a', requests: [], environments: {}, variables: {}, responseData: {}, groups: [], ...over,
});

describe('workspace file actions', () => {
  it('offers file actions on files and creation on folders, with delete marked dangerous', () => {
    expect(menuItems('file').map((i) => i.action)).toEqual(['rename', 'duplicate', 'move', 'reveal', 'delete']);
    expect(menuItems('file').filter((i) => i.danger).map((i) => i.action)).toEqual(['delete']);
    expect(menuItems('folder').map((i) => i.action)).toEqual(['newFile', 'newFolder']);
    for (const item of [...menuItems('file'), ...menuItems('folder')]) expect(item.label).toBeTruthy();
  });

  it('keeps the menu inside the window', () => {
    const viewport = { width: 800, height: 600 };
    expect(menuPosition(100, 100, 5, viewport)).toEqual({ x: 100, y: 100 });
    const corner = menuPosition(795, 598, 5, viewport);
    expect(corner.x).toBeLessThan(800 - 200);
    expect(corner.y).toBeLessThan(600 - 5 * 30);
    expect(menuPosition(-20, -20, 2, viewport)).toEqual({ x: 4, y: 4 });
    // A window smaller than the menu still shows its top left corner.
    expect(menuPosition(50, 50, 5, { width: 100, height: 100 })).toEqual({ x: 4, y: 4 });
  });

  it('names every git status and nothing else', () => {
    const letters = ['modified', 'added', 'untracked', 'deleted', 'renamed', 'conflicted'].map((s) => gitMarker(s)?.letter);
    expect(letters).toEqual(['M', 'A', 'U', 'D', 'R', '!']);
    expect(gitMarker('conflicted')?.label).toBe('Conflicted');
    expect(gitMarker(undefined)).toBeNull();
    expect(gitMarker('')).toBeNull();
    expect(gitMarker('toString')).toBeNull();
    expect(gitMarker('ignored')).toBeNull();
  });

  it('works with folders and names', () => {
    expect(parentFolder('api/users/list.http')).toBe('api/users');
    expect(parentFolder('list.http')).toBe('');
    expect(joinFolder('api', ' new ')).toBe('api/new');
    expect(joinFolder('', 'new')).toBe('new');
    expect(stemLength('list.http')).toBe(4);
    expect(stemLength('a.b.rest')).toBe(3);
    expect(stemLength('noext')).toBe(5);
    expect(stemLength('.http')).toBe(5);
  });

  it('says where a deleted file went', () => {
    expect(trashMessage('a.http', '/Users/me/.Trash/a.http')).toBe('Moved a.http to the Trash');
    expect(trashMessage('a.http', '/w/.rawrequest-trash/a 2.http')).toContain('.rawrequest-trash');
    expect(trashMessage('a.http', 'C:\\w\\.rawrequest-trash\\a.http')).toContain('.rawrequest-trash');
  });
});

describe('retargetTabs', () => {
  const files = [tab({ filePath: '/w/a.http', content: 'edited' }), tab({ filePath: '/w/b.http', name: 'b.http' }), tab({ id: 'untitled-1', name: 'Untitled' })];

  it('returns the same array when the file is not open', () => {
    expect(retargetTabs(files, '/w/c.http', '/w/d.http')).toBe(files);
    expect(retargetTabs(files, '/w/c.http', null)).toBe(files);
    expect(retargetTabs(files, '', '/w/d.http')).toBe(files);
  });

  it('points the tab of a renamed or moved file at the new path and keeps what was typed', () => {
    const next = retargetTabs(files, '/w/a.http', '/w/sub/renamed.http');
    expect(next[0]).toMatchObject({ filePath: '/w/sub/renamed.http', id: '/w/sub/renamed.http', name: 'renamed.http', content: 'edited', savedContent: 'GET /a' });
    expect(next[1]).toBe(files[1]);
    expect(next[2]).toBe(files[2]);
    expect(files[0].filePath).toBe('/w/a.http');
    expect(next.some((f) => f.filePath === '/w/a.http')).toBe(false);
  });

  it('leaves the tab of a deleted file open, unsaved and without a path', () => {
    const next = retargetTabs(files, '/w/b.http', null, () => 'fresh-id');
    expect(next[1].filePath).toBeUndefined();
    expect(next[1].id).toBe('fresh-id');
    expect(next[1].content).toBe('GET /a');
    // Different from the content, which is what marks a tab as unsaved.
    expect(next[1].savedContent).not.toBe(next[1].content);
    expect(next[1].name).toBe('b.http');
    expect(next[0]).toBe(files[0]);
  });

  it('gives each deleted tab an id of its own', () => {
    const twice = [tab({ filePath: '/w/a.http' }), tab({ filePath: '/w/a.http' })];
    const next = retargetTabs(twice, '/w/a.http', null);
    expect(next[0].id).not.toBe(next[1].id);
    expect(next[0].id).not.toBe('/w/a.http');
  });
});
