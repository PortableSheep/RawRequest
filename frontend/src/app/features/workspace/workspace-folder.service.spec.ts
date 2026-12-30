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
});
