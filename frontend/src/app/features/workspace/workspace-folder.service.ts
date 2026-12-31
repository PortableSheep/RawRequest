import { Injectable, computed, inject, signal } from '@angular/core';
import { APP_BRIDGE } from '../../services/app-bridge.contract';
import { WorkspaceStateService } from '../../services/workspace-state.service';
import { basename } from '../../utils/path';
import { withOpenTabs, type TreeFile } from './workspace-tree.logic';

const FOLDER_KEY = 'rawrequest_workspace_folder';
const SIDEBAR_KEY = 'rawrequest_sidebar_open';

/** The folder in the sidebar and its request files. */
@Injectable({ providedIn: 'root' })
export class WorkspaceFolderService {
  private readonly bridge = inject(APP_BRIDGE);
  private readonly ws = inject(WorkspaceStateService);
  private readonly onDisk = signal<TreeFile[]>([]);
  private refreshId = 0;

  readonly folder = signal(localStorage.getItem(FOLDER_KEY) ?? '');
  readonly name = computed(() => basename(this.folder()) || this.folder());
  readonly files = computed(() => withOpenTabs(this.onDisk(), this.ws.files()));
  readonly loading = signal(false);
  readonly error = signal('');
  readonly sidebarOpen = signal(localStorage.getItem(SIDEBAR_KEY) === 'true');

  toggleSidebar(open = !this.sidebarOpen()): void {
    this.sidebarOpen.set(open);
    localStorage.setItem(SIDEBAR_KEY, String(open));
  }

  async chooseFolder(): Promise<void> {
    const folder = await this.bridge.openFolderDialog();
    if (!folder) return;
    this.folder.set(folder);
    localStorage.setItem(FOLDER_KEY, folder);
    this.onDisk.set([]);
    this.toggleSidebar(true);
    await this.refresh();
  }

  closeFolder(): void {
    this.refreshId++;
    this.loading.set(false);
    this.folder.set('');
    this.onDisk.set([]);
    this.error.set('');
    localStorage.removeItem(FOLDER_KEY);
  }

  async refresh(): Promise<void> {
    const folder = this.folder();
    if (!folder) return;
    // Only the latest refresh may report; an older one can finish after it.
    const id = ++this.refreshId;
    this.loading.set(true);
    try {
      const files = (await this.bridge.listWorkspace(folder)) ?? [];
      if (id !== this.refreshId) return;
      this.onDisk.set(files);
      this.error.set('');
    } catch (e: any) {
      if (id === this.refreshId) this.error.set(`This folder can't be read: ${e?.message || e}`);
    } finally {
      if (id === this.refreshId) this.loading.set(false);
    }
  }

  /** Creates a file, relative to the folder, and opens it. */
  async createFile(name: string): Promise<void> {
    const path = await this.bridge.createHttpFile(this.folder(), name);
    await this.refresh();
    await this.ws.openPath(path);
  }
}
