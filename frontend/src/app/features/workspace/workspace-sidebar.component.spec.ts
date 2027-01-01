import { signal } from '@angular/core';
import { TestBed, type ComponentFixture } from '@angular/core/testing';
import { APP_BRIDGE } from '../../services/app-bridge.contract';
import { ConfirmDialogService } from '../../services/confirm-dialog.service';
import { RequestExecutionService } from '../../services/request-execution.service';
import { ToastService } from '../../services/toast.service';
import { WorkspaceStateService } from '../../services/workspace-state.service';
import { WorkspaceSidebarComponent } from './workspace-sidebar.component';

describe('WorkspaceSidebarComponent', () => {
  let fixture: ComponentFixture<WorkspaceSidebarComponent>;
  const current = signal<{ filePath?: string }>({});
  const tabs = signal<any[]>([]);
  const ws = { files: tabs, currentFileView: current, openPath: vi.fn().mockResolvedValue(true), tabsLocked: signal(false), onFilesChange: vi.fn((next: any[]) => tabs.set(next)) };
  const toast = { error: vi.fn(), success: vi.fn(), info: vi.fn() };
  const bridge = {
    openFolderDialog: vi.fn().mockResolvedValue('/w'),
    listWorkspace: vi.fn().mockResolvedValue([{ path: '/w/a.http', name: 'a.http', requests: [{ index: 2, name: 'Ping', method: 'GET', url: '/ping', group: '' }] }]),
    createHttpFile: vi.fn().mockResolvedValue('/w/new.http'),
    listWorkspaceFolders: vi.fn().mockResolvedValue([]),
    workspaceGitStatus: vi.fn().mockResolvedValue({}),
    renameWorkspaceFile: vi.fn().mockResolvedValue('/w/b.http'),
    moveWorkspaceFile: vi.fn().mockResolvedValue('/w/api/a.http'),
    duplicateWorkspaceFile: vi.fn().mockResolvedValue('/w/a copy.http'),
    deleteWorkspaceFile: vi.fn().mockResolvedValue('/home/.Trash/a.http'),
    createWorkspaceFolder: vi.fn().mockResolvedValue('/w/api/new'),
    revealInFinder: vi.fn().mockResolvedValue(undefined),
  };
  const nested = [
    { path: '/w/api/list.http', name: 'api/list.http', requests: [] },
    { path: '/w/a.http', name: 'a.http', requests: [] },
  ];
  const menuLabels = () => Array.from(el().querySelectorAll('[role=menuitem]')).map((i) => i.textContent?.trim());
  const choose = async (label: string) => {
    Array.from(el().querySelectorAll<HTMLElement>('[role=menuitem]')).find((i) => i.textContent?.trim() === label)!.click();
    await settle();
  };
  const type = async (selector: string, value: string, key = 'Enter') => {
    const input = el().querySelector<HTMLInputElement>(selector)!;
    input.value = value;
    input.dispatchEvent(new KeyboardEvent('keydown', { key }));
    await settle();
  };
  const el = () => fixture.nativeElement as HTMLElement;
  const settle = async () => {
    await fixture.whenStable();
    fixture.detectChanges();
  };
  const click = async (selector: string) => {
    (el().querySelector(selector) as HTMLElement).click();
    await settle();
  };

  async function start(folder = '/w'): Promise<void> {
    localStorage.clear();
    if (folder) localStorage.setItem('rawrequest_workspace_folder', folder);
    vi.clearAllMocks();
    current.set({});
    tabs.set([]);
    TestBed.configureTestingModule({
      providers: [
        { provide: WorkspaceStateService, useValue: ws },
        { provide: APP_BRIDGE, useValue: bridge },
        { provide: RequestExecutionService, useValue: { isRequestRunningSignal: signal(false) } },
        { provide: ToastService, useValue: toast },
      ],
    });
    fixture = TestBed.createComponent(WorkspaceSidebarComponent);
    fixture.detectChanges();
    await settle();
  }

  it('asks for a folder first', async () => {
    await start('');
    expect(bridge.listWorkspace).not.toHaveBeenCalled();
    await click('.rr-btn--primary');
    expect(el().querySelector('.tree__label')?.textContent).toBe('a');
    expect(localStorage.getItem('rawrequest_workspace_folder')).toBe('/w');
  });

  it('opens a file, shows its requests, and runs or selects them', async () => {
    await start();
    const events: unknown[] = [];
    fixture.componentInstance.requestSelect.subscribe((r) => events.push(['select', r]));
    fixture.componentInstance.requestRun.subscribe((r) => events.push(['run', r]));
    await click('.tree__main');
    expect(ws.openPath).toHaveBeenCalledWith('/w/a.http');
    await click('li:nth-child(2) .tree__main');
    await click('li:nth-child(2) .tree__action');
    expect(events).toEqual([['select', { path: '/w/a.http', index: 2 }], ['run', { path: '/w/a.http', index: 2 }]]);
  });

  it('creates a file and opens it', async () => {
    await start();
    await click('[aria-label="New file"]');
    const input = el().querySelector<HTMLInputElement>('[aria-label="New file name"]')!;
    input.value = 'new';
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
    await settle();
    expect(bridge.createHttpFile).toHaveBeenCalledWith('/w', 'new');
    expect(ws.openPath).toHaveBeenCalledWith('/w/new.http');
  });

  it('says when the folder cannot be read', async () => {
    bridge.listWorkspace.mockRejectedValueOnce(new Error('gone'));
    await start();
    expect(el().querySelector('[role=alert]')?.textContent).toContain('gone');
  });

  it('creates a folder from the header', async () => {
    await start();
    await click('[aria-label="New folder"]');
    await type('[aria-label="New folder name"]', 'api/users');
    expect(bridge.createWorkspaceFolder).toHaveBeenCalledWith('/w', 'api/users');
    expect(el().querySelector('[aria-label="New folder name"]')).toBeNull();
  });

  it('shows empty folders and a labelled git marker on changed files', async () => {
    bridge.listWorkspaceFolders.mockResolvedValueOnce(['drafts']);
    bridge.workspaceGitStatus.mockResolvedValueOnce({ 'a.http': 'modified' });
    await start();
    await settle();
    expect(Array.from(el().querySelectorAll('.tree__label')).map((l) => l.textContent)).toEqual(['drafts', 'a']);
    const marker = el().querySelector('.tree__git')!;
    expect(marker.textContent).toBe('M');
    expect(marker.getAttribute('aria-label')).toBe('Git: Modified');
    expect(marker.getAttribute('title')).toBe('Git: Modified');
  });

  it('shows no git marker on an unchanged file', async () => {
    await start();
    expect(el().querySelector('.tree__git')).toBeNull();
  });

  it('opens the file menu from the more button and from a right-click, but not on requests', async () => {
    await start();
    const more = el().querySelector<HTMLElement>('[aria-label="More actions for a"]')!;
    expect(more.getAttribute('aria-haspopup')).toBe('menu');
    more.click();
    await settle();
    expect(menuLabels()).toEqual(['Rename', 'Duplicate', 'Move to folder…', 'Show in file manager', 'Delete']);
    expect(el().querySelector('[role=menu]')?.getAttribute('aria-label')).toBe('Actions for a');
    expect(more.getAttribute('aria-expanded')).toBe('true');
    await click('.rr-menu-backdrop');
    expect(el().querySelector('[role=menu]')).toBeNull();

    const event = new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 30, clientY: 40 });
    el().querySelector('li')!.dispatchEvent(event);
    await settle();
    expect(event.defaultPrevented).toBe(true);
    expect(menuLabels()).toHaveLength(5);
    await click('.rr-menu-backdrop');

    await click('.tree__main');
    const onRequest = new MouseEvent('contextmenu', { bubbles: true, cancelable: true });
    el().querySelector('li:nth-child(2)')!.dispatchEvent(onRequest);
    await settle();
    expect(el().querySelector('[role=menu]')).toBeNull();
  });

  it('renames a file in place and retargets its open tab', async () => {
    await start();
    tabs.set([{ id: '/w/a.http', name: 'a.http', filePath: '/w/a.http', content: 'x', savedContent: 'x', requests: [] }]);
    await click('[aria-label="More actions for a"]');
    await choose('Rename');
    const input = el().querySelector<HTMLInputElement>('[aria-label="New name for a.http"]')!;
    expect(input.value).toBe('a.http');
    expect(el().querySelector('li .tree__main')).toBeNull();
    await type('[aria-label="New name for a.http"]', 'b');
    expect(bridge.renameWorkspaceFile).toHaveBeenCalledWith('/w', '/w/a.http', 'b');
    expect(tabs()[0].filePath).toBe('/w/b.http');
    expect(el().querySelector('.tree__edit')).toBeNull();
  });

  it('starts a rename with F2 and gives it up with Escape or an empty name', async () => {
    await start();
    el().querySelector('.tree__main')!.dispatchEvent(new KeyboardEvent('keydown', { key: 'F2', bubbles: true }));
    await settle();
    await type('.tree__edit', 'ignored', 'Escape');
    expect(el().querySelector('.tree__edit')).toBeNull();
    await click('[aria-label="More actions for a"]');
    await choose('Rename');
    await type('.tree__edit', '  ');
    expect(el().querySelector('.tree__edit')).toBeNull();
    expect(bridge.renameWorkspaceFile).not.toHaveBeenCalled();
  });

  it('keeps the field open and says why when a rename is refused', async () => {
    bridge.renameWorkspaceFile.mockRejectedValueOnce('a file with that name already exists');
    await start();
    await click('[aria-label="More actions for a"]');
    await choose('Rename');
    await type('.tree__edit', 'taken');
    expect(toast.error).toHaveBeenCalledWith(expect.stringContaining('already exists'));
    expect(el().querySelector('.tree__edit')).not.toBeNull();
  });

  it('moves a file to a folder, offering the known folders, and to the top with an empty name', async () => {
    bridge.listWorkspace.mockResolvedValue(nested);
    bridge.listWorkspaceFolders.mockResolvedValue(['api']);
    await start();
    await click('[aria-label="More actions for list"]');
    await choose('Move to folder…');
    const input = el().querySelector<HTMLInputElement>('.tree__edit')!;
    expect(input.value).toBe('api');
    expect(input.getAttribute('list')).toBe('workspace-folders');
    expect(Array.from(el().querySelectorAll('datalist option')).map((o) => o.getAttribute('value'))).toEqual(['api']);
    await type('.tree__edit', '');
    expect(bridge.moveWorkspaceFile).toHaveBeenCalledWith('/w', '/w/api/list.http', '');
    bridge.listWorkspace.mockResolvedValue([{ path: '/w/a.http', name: 'a.http', requests: [{ index: 2, name: 'Ping', method: 'GET', url: '/ping', group: '' }] }]);
    bridge.listWorkspaceFolders.mockResolvedValue([]);
  });

  it('duplicates and reveals a file', async () => {
    await start();
    await click('[aria-label="More actions for a"]');
    await choose('Duplicate');
    expect(bridge.duplicateWorkspaceFile).toHaveBeenCalledWith('/w', '/w/a.http');
    await click('[aria-label="More actions for a"]');
    await choose('Show in file manager');
    expect(bridge.revealInFinder).toHaveBeenCalledWith('/w/a.http');
  });

  it('deletes only after a confirmation, and says where the file went', async () => {
    await start();
    const confirm = TestBed.inject(ConfirmDialogService);
    await click('[aria-label="More actions for a"]');
    await choose('Delete');
    expect(confirm.current()).toMatchObject({ title: 'Delete a.http?', danger: true, confirmLabel: 'Delete', detail: '/w/a.http' });
    expect(bridge.deleteWorkspaceFile).not.toHaveBeenCalled();
    confirm.resolve('cancel');
    await settle();
    expect(bridge.deleteWorkspaceFile).not.toHaveBeenCalled();

    tabs.set([{ id: '/w/a.http', name: 'a.http', filePath: '/w/a.http', content: 'x', savedContent: 'x', requests: [] }]);
    await click('[aria-label="More actions for a"]');
    await choose('Delete');
    expect(confirm.current()?.message).toContain('tab stays open');
    confirm.resolve('confirm');
    await vi.waitFor(() => expect(toast.success).toHaveBeenCalledWith('Moved a.http to the Trash'));
    expect(bridge.deleteWorkspaceFile).toHaveBeenCalledWith('/w', '/w/a.http');
    expect(tabs()[0].filePath).toBeUndefined();
  });

  it('creates files and folders inside a folder from its menu', async () => {
    bridge.listWorkspace.mockResolvedValue(nested);
    await start();
    await click('[aria-label="More actions for api"]');
    expect(menuLabels()).toEqual(['New file here', 'New folder']);
    await choose('New file here');
    expect(el().querySelector('[aria-label="More actions for api"]')).not.toBeNull();
    await type('[aria-label="Name of the new file in api"]', 'users');
    expect(bridge.createHttpFile).toHaveBeenCalledWith('/w', 'api/users');
    await click('[aria-label="More actions for api"]');
    await choose('New folder');
    await type('[aria-label="Name of the new folder in api"]', 'v2');
    expect(bridge.createWorkspaceFolder).toHaveBeenCalledWith('/w', 'api/v2');
    bridge.listWorkspace.mockResolvedValue([{ path: '/w/a.http', name: 'a.http', requests: [{ index: 2, name: 'Ping', method: 'GET', url: '/ping', group: '' }] }]);
  });
});
