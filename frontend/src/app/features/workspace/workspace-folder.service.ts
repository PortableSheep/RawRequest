import { Injectable, computed, inject, signal } from '@angular/core';
import { APP_BRIDGE } from '../../services/app-bridge.contract';
import { WorkspaceStateService } from '../../services/workspace-state.service';
import { basename } from '../../utils/path';
import { retargetTabs } from './workspace-files.logic';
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
  /** Every folder, relative to the workspace, including the empty ones. */
  readonly folders = signal<string[]>([]);
  /** Git status by file name relative to the workspace; empty outside a repository. */
  readonly gitStatus = signal<Record<string, string>>({});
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
    this.folders.set([]);
    this.gitStatus.set({});
    this.toggleSidebar(true);
    await this.refresh();
  }

  closeFolder(): void {
    this.refreshId++;
    this.loading.set(false);
    this.folder.set('');
    this.onDisk.set([]);
    this.folders.set([]);
    this.gitStatus.set({});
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
      // The listing is what matters; folders and git status are extras that may fail.
      const extra = <T>(call: () => Promise<T>, fallback: T) => Promise.resolve().then(call).then((v) => v ?? fallback, () => fallback);
      const [files, folders] = await Promise.all([
        this.bridge.listWorkspace(folder).then((f) => f ?? []),
        extra(() => this.bridge.listWorkspaceFolders(folder), [] as string[]),
      ]);
      if (id !== this.refreshId) return;
      this.onDisk.set(files);
      this.folders.set(folders);
      this.error.set('');
      // Not awaited: git may take a while in a big repository, and nothing waits for the markers.
      void extra(() => this.bridge.workspaceGitStatus(folder), {} as Record<string, string>).then((status) => {
        if (id === this.refreshId) this.gitStatus.set(status);
      });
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

  /** Creates a folder, relative to the workspace. */
  async createFolder(name: string): Promise<void> {
    await this.bridge.createWorkspaceFolder(this.folder(), name);
    await this.refresh();
  }

  /** Renames a file where it is. Its open tab follows it. */
  rename(path: string, newName: string): Promise<string> {
    return this.relocate(path, () => this.bridge.renameWorkspaceFile(this.folder(), path, newName));
  }

  /** Moves a file to a folder relative to the workspace ('' is the top). Its open tab follows it. */
  move(path: string, folder: string): Promise<string> {
    return this.relocate(path, () => this.bridge.moveWorkspaceFile(this.folder(), path, folder));
  }

  async duplicate(path: string): Promise<string> {
    const copy = await this.bridge.duplicateWorkspaceFile(this.folder(), path);
    await this.refresh();
    return copy;
  }

  /**
   * Moves a file to the trash and returns where it went. Its tab stays open
   * as an unsaved file without a path, so nothing typed is lost and saving
   * asks where to put it.
   */
  async remove(path: string): Promise<string> {
    this.refuseDuringRun(path);
    const trashed = await this.bridge.deleteWorkspaceFile(this.folder(), path);
    this.retarget(path, null);
    await this.refresh();
    return trashed;
  }

  isOpen(path: string): boolean {
    return this.ws.files().some((f) => f.filePath === path);
  }

  private async relocate(path: string, change: () => Promise<string>): Promise<string> {
    this.refuseDuringRun(path);
    const next = await change();
    if (next && next !== path) this.retarget(path, next);
    await this.refresh();
    return next;
  }

  /** A running request holds on to its tab, so the file under it must stay put. */
  private refuseDuringRun(path: string): void {
    if (this.ws.tabsLocked() && this.isOpen(path)) {
      throw new Error('this file is open and a request is running. Try again when it has finished.');
    }
  }

  private retarget(from: string, to: string | null): void {
    const files = this.ws.files();
    const next = retargetTabs(files, from, to);
    if (next !== files) this.ws.onFilesChange(next);
  }
}
