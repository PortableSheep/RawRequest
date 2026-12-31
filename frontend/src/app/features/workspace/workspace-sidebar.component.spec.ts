import { signal } from '@angular/core';
import { TestBed, type ComponentFixture } from '@angular/core/testing';
import { APP_BRIDGE } from '../../services/app-bridge.contract';
import { RequestExecutionService } from '../../services/request-execution.service';
import { WorkspaceStateService } from '../../services/workspace-state.service';
import { WorkspaceSidebarComponent } from './workspace-sidebar.component';

describe('WorkspaceSidebarComponent', () => {
  let fixture: ComponentFixture<WorkspaceSidebarComponent>;
  const current = signal<{ filePath?: string }>({});
  const ws = { files: signal([]), currentFileView: current, openPath: vi.fn().mockResolvedValue(true) };
  const bridge = {
    openFolderDialog: vi.fn().mockResolvedValue('/w'),
    listWorkspace: vi.fn().mockResolvedValue([{ path: '/w/a.http', name: 'a.http', requests: [{ index: 2, name: 'Ping', method: 'GET', url: '/ping', group: '' }] }]),
    createHttpFile: vi.fn().mockResolvedValue('/w/new.http'),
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
    TestBed.configureTestingModule({
      providers: [
        { provide: WorkspaceStateService, useValue: ws },
        { provide: APP_BRIDGE, useValue: bridge },
        { provide: RequestExecutionService, useValue: { isRequestRunningSignal: signal(false) } },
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
});
