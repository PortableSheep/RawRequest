import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { APP_BRIDGE } from '../../services/app-bridge.contract';
import { WorkspaceStateService } from '../../services/workspace-state.service';
import { WorkspaceFolderService } from './workspace-folder.service';

describe('WorkspaceFolderService', () => {
  afterEach(() => localStorage.clear());

  it('ignores a slow answer about a folder that was replaced', async () => {
    const pending: Record<string, { resolve: (files: unknown[]) => void; reject: (e: Error) => void }> = {};
    const bridge = {
      openFolderDialog: vi.fn(),
      listWorkspace: (folder: string) => new Promise((resolve, reject) => (pending[folder] = { resolve, reject })),
    };
    TestBed.configureTestingModule({
      providers: [
        { provide: APP_BRIDGE, useValue: bridge },
        { provide: WorkspaceStateService, useValue: { files: signal([]) } },
      ],
    });
    const service = TestBed.inject(WorkspaceFolderService);
    const choose = async (folder: string) => {
      bridge.openFolderDialog.mockResolvedValueOnce(folder);
      const done = service.chooseFolder();
      await vi.waitFor(() => expect(pending[folder]).toBeDefined());
      return done;
    };

    const slow = choose('/slow');
    await vi.waitFor(() => expect(pending['/slow']).toBeDefined());
    const next = choose('/next');
    await vi.waitFor(() => expect(pending['/next']).toBeDefined());
    pending['/slow'].reject(new Error('gone'));
    await slow;
    expect(service.error()).toBe('');
    expect(service.loading()).toBe(true);

    pending['/next'].resolve([{ path: '/next/a.http', name: 'a.http' }]);
    await next;
    expect(service.files()).toHaveLength(1);
    expect(service.loading()).toBe(false);

    const last = service.refresh();
    service.closeFolder();
    pending['/next'].resolve([{ path: '/next/a.http', name: 'a.http' }]);
    await last;
    expect(service.files()).toHaveLength(0);
    expect(service.loading()).toBe(false);
  });

  describe('file actions', () => {
    const tab = (filePath: string | undefined, content = 'GET /x') => ({ id: filePath ?? 'untitled', name: 'x.http', filePath, content, savedContent: content, requests: [] });
    const files = signal<any[]>([]);
    const locked = signal(false);
    const ws = { files, tabsLocked: locked, onFilesChange: vi.fn((next: any[]) => files.set(next)), openPath: vi.fn() };
    const bridge = {
      listWorkspace: vi.fn().mockResolvedValue([{ path: '/w/a.http', name: 'a.http', requests: [] }]),
      listWorkspaceFolders: vi.fn().mockResolvedValue(['api']),
      workspaceGitStatus: vi.fn().mockResolvedValue({ 'a.http': 'modified' }),
      renameWorkspaceFile: vi.fn().mockResolvedValue('/w/b.http'),
      moveWorkspaceFile: vi.fn().mockResolvedValue('/w/api/a.http'),
      duplicateWorkspaceFile: vi.fn().mockResolvedValue('/w/a copy.http'),
      deleteWorkspaceFile: vi.fn().mockResolvedValue('/home/.Trash/a.http'),
      createWorkspaceFolder: vi.fn().mockResolvedValue('/w/new'),
    };
    let service: WorkspaceFolderService;

    beforeEach(() => {
      vi.clearAllMocks();
      localStorage.setItem('rawrequest_workspace_folder', '/w');
      files.set([tab('/w/a.http', 'edited'), tab('/w/other.http'), tab(undefined)]);
      files.update((f) => [{ ...f[0], savedContent: 'GET /x' }, ...f.slice(1)]);
      locked.set(false);
      TestBed.configureTestingModule({
        providers: [{ provide: APP_BRIDGE, useValue: bridge }, { provide: WorkspaceStateService, useValue: ws }],
      });
      service = TestBed.inject(WorkspaceFolderService);
    });

    it('lists folders and git status with the files, and forgets them with the folder', async () => {
      await service.refresh();
      expect(service.folders()).toEqual(['api']);
      await vi.waitFor(() => expect(service.gitStatus()).toEqual({ 'a.http': 'modified' }));
      service.closeFolder();
      expect(service.folders()).toEqual([]);
      expect(service.gitStatus()).toEqual({});
    });

    it('still lists the files when folders or git status cannot be read', async () => {
      bridge.listWorkspaceFolders.mockRejectedValueOnce(new Error('no'));
      bridge.workspaceGitStatus.mockRejectedValueOnce(new Error('no git'));
      await service.refresh();
      expect(service.files()).toHaveLength(1);
      expect(service.error()).toBe('');
      expect(service.folders()).toEqual([]);
      expect(service.gitStatus()).toEqual({});
    });

    it('drops a git status that arrives after the folder was closed', async () => {
      let answer!: (status: Record<string, string>) => void;
      bridge.workspaceGitStatus.mockReturnValueOnce(new Promise((resolve) => (answer = resolve)));
      await service.refresh();
      await vi.waitFor(() => expect(bridge.workspaceGitStatus).toHaveBeenCalled());
      service.closeFolder();
      answer({ 'a.http': 'modified' });
      await Promise.resolve();
      await Promise.resolve();
      expect(service.gitStatus()).toEqual({});
    });

    it('renames a file and points its open tab at the new path', async () => {
      await expect(service.rename('/w/a.http', 'b')).resolves.toBe('/w/b.http');
      expect(bridge.renameWorkspaceFile).toHaveBeenCalledWith('/w', '/w/a.http', 'b');
      expect(files()[0]).toMatchObject({ filePath: '/w/b.http', id: '/w/b.http', name: 'b.http', content: 'edited', savedContent: 'GET /x' });
      expect(files().some((f) => f.filePath === '/w/a.http')).toBe(false);
      expect(files()[1].filePath).toBe('/w/other.http');
      expect(bridge.listWorkspace).toHaveBeenCalled();
    });

    it('moves a file and points its open tab at the new path', async () => {
      await service.move('/w/a.http', 'api');
      expect(bridge.moveWorkspaceFile).toHaveBeenCalledWith('/w', '/w/a.http', 'api');
      expect(files()[0].filePath).toBe('/w/api/a.http');
    });

    it('does not touch the tabs of a file that is not open, or when nothing moved', async () => {
      await service.rename('/w/closed.http', 'b');
      bridge.renameWorkspaceFile.mockResolvedValueOnce('/w/a.http');
      await service.rename('/w/a.http', 'a.http');
      expect(ws.onFilesChange).not.toHaveBeenCalled();
    });

    it('leaves the tabs alone when the backend refuses', async () => {
      bridge.renameWorkspaceFile.mockRejectedValueOnce('a file with that name already exists');
      await expect(service.rename('/w/a.http', 'other')).rejects.toBe('a file with that name already exists');
      bridge.deleteWorkspaceFile.mockRejectedValueOnce('no');
      await expect(service.remove('/w/a.http')).rejects.toBe('no');
      expect(ws.onFilesChange).not.toHaveBeenCalled();
      expect(files()[0].filePath).toBe('/w/a.http');
    });

    it('deletes a file and leaves its tab open, unsaved and without a path', async () => {
      await expect(service.remove('/w/a.http')).resolves.toBe('/home/.Trash/a.http');
      expect(bridge.deleteWorkspaceFile).toHaveBeenCalledWith('/w', '/w/a.http');
      const [gone] = files();
      expect(gone.filePath).toBeUndefined();
      expect(gone.id).not.toBe('/w/a.http');
      expect(gone.content).toBe('edited');
      expect(gone.savedContent).not.toBe(gone.content);
      expect(files()).toHaveLength(3);
    });

    it('refuses to rename, move or delete an open file while a request runs', async () => {
      locked.set(true);
      await expect(service.rename('/w/a.http', 'b')).rejects.toThrow(/request is running/);
      await expect(service.move('/w/a.http', 'api')).rejects.toThrow(/request is running/);
      await expect(service.remove('/w/a.http')).rejects.toThrow(/request is running/);
      expect(bridge.renameWorkspaceFile).not.toHaveBeenCalled();
      expect(bridge.moveWorkspaceFile).not.toHaveBeenCalled();
      expect(bridge.deleteWorkspaceFile).not.toHaveBeenCalled();
      // A file without a tab is not part of the run.
      await service.rename('/w/closed.http', 'b');
      expect(bridge.renameWorkspaceFile).toHaveBeenCalledWith('/w', '/w/closed.http', 'b');
    });

    it('duplicates a file and creates a folder, then lists again', async () => {
      await expect(service.duplicate('/w/a.http')).resolves.toBe('/w/a copy.http');
      await service.createFolder('api/new');
      expect(bridge.createWorkspaceFolder).toHaveBeenCalledWith('/w', 'api/new');
      expect(bridge.listWorkspace).toHaveBeenCalledTimes(2);
      expect(ws.onFilesChange).not.toHaveBeenCalled();
    });
  });
});
