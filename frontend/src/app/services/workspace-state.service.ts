import { Injectable, inject, signal, computed, effect } from '@angular/core';
import { effectiveEnvironments, effectiveVariables, envNamesOf } from '../utils/shared-env';
import type { FileTab, HistoryItem } from '../models/http.models';
import { generateFileId, isFileDirty, normalizeFileTab } from '../utils/file-tab-utils';
import { WorkspaceFacadeService, type ImportCollectionResult, type ImportSource, type OpenFileResult } from './workspace-facade.service';
import { HttpService } from './http.service';
import { HistoryStoreService } from './history-store.service';
import { ConfirmDialogService } from './confirm-dialog.service';
import { APP_BRIDGE } from './app-bridge.contract';
import { EventTransportService } from './event-transport.service';
import { SecretService } from './secret.service';
import { ToastService } from './toast.service';
import {
  deriveAppStateFromWorkspaceUpdate,
} from '../logic/app/workspace-update.logic';
import { decideHistorySyncForWorkspaceState } from '../logic/app/history-sync.logic';
import { pruneSessionVariables } from './request-manager/request-manager.logic';
import { isFileContentFunctionallyEqual } from './workspace-state.normalize';

/**
 * Centralized reactive state store for workspace data.
 * Child components inject this to access file/tab/env state
 * instead of receiving data via @Input() prop drilling.
 */
@Injectable({ providedIn: 'root' })
export class WorkspaceStateService {
  private readonly workspace = inject(WorkspaceFacadeService);
  private readonly httpService = inject(HttpService);
  private readonly historyStore = inject(HistoryStoreService);
  private readonly confirm = inject(ConfirmDialogService);
  private readonly appBridge = inject(APP_BRIDGE);
  private readonly events = inject(EventTransportService);
  private readonly secretService = inject(SecretService);
  private readonly toast = inject(ToastService);

  constructor() {
    effect(() => {
      const path = this.currentFileView().filePath;
      this.secretService.activeFilePath.set(path && path.length ? path : null);
    });

    effect(() => {
      const paths = this.files()
        .map((f) => f.filePath)
        .filter((p): p is string => !!p && p.length > 0);

      this.appBridge.watchFiles(paths).catch((err) => {
        console.warn('Failed to call WatchFiles:', err);
      });
    });

    // file-externally-modified is emitted directly by the desktop App
    // process's file-watcher via the Wails runtime event bus; it never
    // reaches the standalone service backend's SSE broker, so this must
    // stay pinned to 'wails' rather than the 'auto' (SSE-preferring)
    // default.
    this.events.on(
      'file-externally-modified',
      (data: { filePath: string; content: string }) => {
        this.handleExternalFileModification(data.filePath, data.content);
      },
      'wails'
    );
  }

  /** External edits that arrived mid-run; applied once the run finishes. */
  private readonly deferredExternalModifications = new Map<string, string>();

  private handleExternalFileModification(filePath: string, newContent: string): void {
    if (this.tabsLocked()) {
      // Reloading reparses the file and can shift request indices under an
      // in-flight run, so wait until it completes.
      this.deferredExternalModifications.set(filePath, newContent);
      return;
    }
    const files = this.files();
    const index = files.findIndex((f) => f.filePath === filePath);
    if (index === -1) return;

    const file = files[index];
    if (file.content === newContent) {
      return; // Content is identical
    }

    // Defensive: ignore whitespace-only churn (e.g. CRLF/LF flip from another
    // tool, trailing-newline normalization). The file watcher polls on mtime
    // alone, so any tool that re-saves a byte-identical buffer with different
    // line endings would otherwise trigger a silent reload, replace the
    // editor doc, and reset the user's scroll position.
    if (isFileContentFunctionallyEqual(file.content, newContent)) {
      return;
    }

    const isDirty = isFileDirty(file);

    if (!isDirty) {
      // Silent auto-reload!
      this.reloadFileFromDisk(filePath, newContent);
      return;
    }

    // The user has unsaved changes: ask in-app instead of a native confirm().
    void this.confirm
      .ask({
        title: 'File changed on disk',
        message: `"${file.name || 'Untitled'}" was modified by another program, but you have unsaved changes in RawRequest.`,
        detail: filePath,
        confirmLabel: 'Reload from disk',
        cancelLabel: 'Keep my changes',
        danger: true,
      })
      .then((result) => {
        if (result === 'confirm') {
          this.reloadFileFromDisk(filePath, newContent);
        }
      });
  }

  private reloadFileFromDisk(filePath: string, newContent: string): void {
    const files = this.files();
    const index = files.findIndex((f) => f.filePath === filePath);
    if (index === -1) return;

    const updated = this.workspace.updateFileContent(files, index, newContent);

    const updatedFiles = [...updated.files];
    updatedFiles[index] = {
      ...updatedFiles[index],
      savedContent: newContent
    };

    this.files.set(updatedFiles);
    if (index === this.currentFileIndex()) {
      this.currentEnv.set(updated.currentEnv || '');
    }
  }

  readonly LAST_SESSION_KEY = 'rawrequest_last_session';

  private readonly tabEditorStates = new Map<string, { scroll: number; cursor: number }>();

  saveTabEditorState(fileId: string, scroll: number, cursor: number): void {
    this.tabEditorStates.set(fileId, { scroll, cursor });
  }

  getTabEditorState(fileId: string): { scroll: number; cursor: number } | undefined {
    return this.tabEditorStates.get(fileId);
  }

  // --- Core writable signals ---
  readonly files = signal<FileTab[]>([]);
  readonly currentFileIndex = signal<number>(0);
  readonly currentEnv = signal<string>('');
  readonly history = signal<HistoryItem[]>([]);
  readonly selectedHistoryItem = signal<HistoryItem | null>(null);

  private readonly emptyFile: FileTab = {
    id: 'empty',
    name: '',
    content: '',
    requests: [],
    environments: {},
    variables: {},
    responseData: {},
    groups: [],
    selectedEnv: '',
  };

  // --- Computed state ---
  readonly currentFileView = computed<FileTab>(() => {
    const files = this.files();
    const index = this.currentFileIndex();
    return files[index] || this.emptyFile;
  });

  readonly currentFileEnvironments = computed<string[]>(() => {
    const file = this.currentFileView();
    return envNamesOf(file);
  });

  /** What the editor completes, lints and previews: the file plus its environment files. */
  readonly currentEnvironments = computed(() => effectiveEnvironments(this.currentFileView()));
  readonly currentVariables = computed(() => effectiveVariables(this.currentFileView()));

  readonly currentFileRequestNames = computed<string[]>(() => {
    const file = this.currentFileView();
    return (file.requests || []).map((r) => r.name || '');
  });

  /**
   * True while a request is running. Blocks tab switches/opens/closes/
   * reorders, environment changes and external-file reloads so the run's
   * file, env and request indices stay stable until it completes.
   */
  readonly tabsLocked = signal(false);

  setTabsLocked(locked: boolean): void {
    this.tabsLocked.set(locked);
    if (!locked && this.deferredExternalModifications.size) {
      const pending = [...this.deferredExternalModifications];
      this.deferredExternalModifications.clear();
      for (const [filePath, content] of pending) {
        this.handleExternalFileModification(filePath, content);
      }
    }
  }

  /** Returns true (and notifies the user) when tab changes are blocked. */
  private rejectIfTabsLocked(): boolean {
    if (!this.tabsLocked()) return false;
    this.toast.info('Tabs are locked while a request is running. Press Esc to cancel.');
    return true;
  }

  /** Per-tab dirty flags (true = unsaved changes). */
  readonly dirtyTabs = computed<boolean[]>(() => this.files().map((f) => isFileDirty(f)));

  /** True when any open tab has unsaved changes. */
  readonly hasUnsavedChanges = computed(() => this.files().some((f) => isFileDirty(f)));

  /** Delete stored history for the current file (disk + cache + UI). */
  async clearCurrentFileHistory(): Promise<void> {
    const file = this.getCurrentFile();
    if (!file || file.id === 'empty') return;
    await this.historyStore.clearFor(file.id, file.filePath);
    if (this.files()[this.currentFileIndex()]?.id === file.id) {
      this.history.set([]);
    }
  }

  // --- State mutations ---

  /** Apply a derived workspace state update (files, index, env). */
  applyState(next: { files: FileTab[]; currentFileIndex: number; currentEnv: string; activeFileId?: string | null }): void {
    this.files.set(next.files);
    this.currentFileIndex.set(next.currentFileIndex);
    this.currentEnv.set(next.currentEnv || '');
  }

  /** Get the current file (non-signal accessor for imperative code). */
  getCurrentFile(): FileTab {
    const files = this.files();
    const index = this.currentFileIndex();
    return files[index] || this.emptyFile;
  }

  /** Replace a single file in the files array. */
  replaceFileAtIndex(index: number, newFile: FileTab): void {
    const updated = this.workspace.replaceFileAtIndex(this.files(), index, newFile);
    this.files.set(updated);
    this.httpService.saveFiles(updated);
    this.workspace.persistSessionState(this.LAST_SESSION_KEY, updated, this.currentFileIndex());
  }

  /** Update the active request index of the current tab. */
  setActiveRequestIndex(index: number | null): void {
    const files = this.files();
    const currentIdx = this.currentFileIndex();
    const activeFile = files[currentIdx];
    if (activeFile) {
      const updated = [...files];
      updated[currentIdx] = { ...activeFile, activeRequestIndex: index };
      this.files.set(updated);
      this.httpService.saveFiles(updated);
    }
  }

  // --- High-level workspace operations ---

  /** Load files from storage and initialize workspace. Returns true if a new tab needs to be created. */
  loadFiles(): boolean {
    const init = this.workspace.initializeFromStorage(this.LAST_SESSION_KEY);
    if (init.shouldAddNewTab) {
      this.addNewTab();
      return true;
    }

    const next = this.workspace.deriveWithEnvSync(init);
    this.applyState(next);
    this.loadHistoryForFile(next.activeFileId || undefined);
    return false;
  }

  /** Handle files changing (e.g., from request manager). */
  onFilesChange(files: FileTab[]): void {
    const normalized = this.workspace.normalizeFiles(files);
    this.files.set(normalized);

    const synced = this.workspace.syncCurrentEnvWithFile(normalized, this.currentFileIndex());
    if (synced.files !== normalized) {
      this.files.set(synced.files);
    }
    this.currentEnv.set(synced.currentEnv || '');

    const historyDecision = decideHistorySyncForWorkspaceState({
      files: this.files(),
      currentFileIndex: this.currentFileIndex(),
      getCachedHistory: (fileId) => this.historyStore.get(fileId),
    });
    this.history.set(historyDecision.history);
    if (historyDecision.fileIdToLoad) {
      this.loadHistoryForFile(historyDecision.fileIdToLoad);
    }
    this.workspace.persistSessionState(this.LAST_SESSION_KEY, this.files(), this.currentFileIndex());
    this.httpService.saveFiles(this.files());
  }

  /** Handle current file index changing (tab switch). */
  onCurrentFileIndexChange(index: number): void {
    if (index !== this.currentFileIndex() && this.rejectIfTabsLocked()) return;
    this.currentFileIndex.set(index);

    const synced = this.workspace.syncCurrentEnvWithFile(this.files(), index);
    if (synced.files !== this.files()) {
      this.files.set(synced.files);
    }
    this.currentEnv.set(synced.currentEnv || '');

    const historyDecision = decideHistorySyncForWorkspaceState({
      files: this.files(),
      currentFileIndex: index,
      getCachedHistory: (fileId) => this.historyStore.get(fileId),
    });
    this.history.set(historyDecision.history);
    if (historyDecision.fileIdToLoad) {
      this.loadHistoryForFile(historyDecision.fileIdToLoad);
    }
    this.workspace.persistSessionState(this.LAST_SESSION_KEY, this.files(), this.currentFileIndex());
    this.httpService.saveFiles(this.files());
  }

  /** Handle environment change. */
  onCurrentEnvChange(env: string): void {
    if (this.tabsLocked()) return;
    const file = this.files()[this.currentFileIndex()];
    if (file) {
      this.replaceFileAtIndex(this.currentFileIndex(), { ...file, selectedEnv: env });
    }
    this.currentEnv.set(env);
  }

  /** Handle editor content changes with immediate raw update. */
  updateFileContent(content: string): void {
    const updated = this.workspace.updateFileContent(
      this.files(),
      this.currentFileIndex(),
      content,
    );
    this.files.set(this.keepSessionVariables(updated.files, this.currentFileIndex()));
    this.currentEnv.set(updated.currentEnv || '');
  }

  private keepSessionVariables(files: FileTab[], index: number): FileTab[] {
    const before = this.files()[index];
    const after = files[index];
    if (!before?.sessionVariables || !after) return files;
    const next = [...files];
    next[index] = { ...after, sessionVariables: pruneSessionVariables(before, after) };
    return next;
  }

  /** Forget values captured by scripts, plus cookies and OAuth tokens. */
  async clearSession(): Promise<void> {
    const file = this.getCurrentFile();
    await this.httpService.clearSession(file);
    this.files.update((files) => files.map((f) => (f.id === file.id ? { ...f, sessionVariables: {} } : f)));
  }

  /** Immediately update raw content without parsing (used before debounced parse). */
  updateRawContent(content: string): void {
    const currentFile = this.files()[this.currentFileIndex()];
    if (currentFile) {
      const quickUpdate = [...this.files()];
      quickUpdate[this.currentFileIndex()] = { ...currentFile, content };
      this.files.set(quickUpdate);
      this.httpService.saveFiles(quickUpdate);
    }
  }

  /** Close a tab. */
  closeTab(index: number): void {
    if (this.rejectIfTabsLocked()) return;
    const next = this.workspace.closeTabDerived(
      this.LAST_SESSION_KEY, this.files(), this.currentFileIndex(), index,
    );
    this.applyState(next);
    this.loadHistoryForFile(next.activeFileId || undefined);
  }

  /** Close all tabs except the one at keepIndex. */
  closeOtherTabs(keepIndex: number): void {
    if (this.rejectIfTabsLocked()) return;
    const next = this.workspace.closeOtherTabsDerived(
      this.LAST_SESSION_KEY, this.files(), keepIndex,
    );
    this.applyState(next);
    this.loadHistoryForFile(next.activeFileId || undefined);
  }

  /** Add a new empty tab. */
  addNewTab(): void {
    if (this.rejectIfTabsLocked()) return;
    const next = this.workspace.addNewTabDerived(this.LAST_SESSION_KEY, this.files());
    this.applyState(next);
    this.history.set([]);
  }

  /** Add a file from raw content (used for first-run, import). */
  addFileFromContent(fileName: string, content: string, filePath?: string): void {
    if (this.rejectIfTabsLocked()) return;
    const next = this.workspace.addFileFromContentDerived(
      this.LAST_SESSION_KEY, this.files(), fileName, content, filePath,
    );
    this.applyState(next);
    this.history.set([]);
    if (next.activeFileId) {
      this.loadHistoryForFile(next.activeFileId);
    }
  }

  /** Reorder tabs via drag-and-drop. */
  reorderTabs(fromIndex: number, toIndex: number): void {
    if (this.rejectIfTabsLocked()) return;
    const next = this.workspace.reorderTabsDerived(
      this.LAST_SESSION_KEY, this.files(), this.currentFileIndex(), fromIndex, toIndex,
    );
    this.applyState(next);
  }

  /** Open file(s) from disk via native dialog. Returns true if files were opened. */
  async openFilesFromDisk(): Promise<boolean> {
    if (this.rejectIfTabsLocked()) return false;
    return this.showOpened(await this.workspace.openFilesFromDisk(this.LAST_SESSION_KEY, this.files()));
  }

  /** Opens a file by path, or switches to its tab. */
  async openPath(path: string): Promise<boolean> {
    if (this.getCurrentFile().filePath === path) return true;
    if (this.rejectIfTabsLocked()) return false;
    return this.showOpened(await this.workspace.openPaths(this.LAST_SESSION_KEY, this.files(), [path]));
  }

  private showOpened(results: OpenFileResult[]): boolean {
    if (!results.length) return false;

    const lastResult = results[results.length - 1];
    this.applyState(lastResult.state);
    if (lastResult.isNewFile) {
      this.history.set([]);
    }
    this.loadHistoryForFile(lastResult.state.activeFileId || undefined);
    return true;
  }

  /** Imports collections from other API clients. Null when nothing was imported. */
  async importCollection(source: ImportSource): Promise<Pick<ImportCollectionResult, 'count' | 'warnings'> | null> {
    if (this.rejectIfTabsLocked()) return null;
    const result = await this.workspace.importCollectionFromDisk(
      this.LAST_SESSION_KEY, this.files(), source,
    );
    if (!result) return null;

    this.applyState(result.state);
    this.history.set([]);
    this.loadHistoryForFile(result.state.activeFileId || undefined);
    return { count: result.count, warnings: result.warnings };
  }

  /** Open/upsert the examples tab. */
  async openExamplesFile(): Promise<void> {
    if (this.rejectIfTabsLocked()) return;
    const result = await this.appBridge.getExamplesFile();
    const content = result?.content || '';
    const name = result?.filePath || 'Examples.http';

    const updated = this.workspace.upsertExamplesTab(
      this.LAST_SESSION_KEY, this.files(), content, name,
    );

    const next = deriveAppStateFromWorkspaceUpdate(updated);
    this.applyState(next);

    if (next.activeFileId === '__examples__') {
      this.history.set([]);
    }
  }

  /** Open/upsert the mock demo tab. */
  async openMockDemoFile(): Promise<void> {
    if (this.rejectIfTabsLocked()) return;
    const result = await this.appBridge.getMockDemoFile();
    const content = result?.content || '';
    const name = result?.filePath || 'mock_demo.http';

    const updated = this.workspace.upsertMockDemoTab(
      this.LAST_SESSION_KEY, this.files(), content, name,
    );

    const next = deriveAppStateFromWorkspaceUpdate(updated);
    this.applyState(next);

    if (next.activeFileId === '__mock_demo__') {
      this.history.set([]);
    }
  }

  /** Handle history updates from request execution. */
  onHistoryUpdated(event: { fileId: string; history: HistoryItem[] }): void {
    this.historyStore.set(event.fileId, event.history);
    const activeFile = this.files()[this.currentFileIndex()];
    if (activeFile && activeFile.id === event.fileId) {
      this.history.set(event.history);
    }
  }

  /** Load history for a given file ID. */
  loadHistoryForFile(fileId?: string): void {
    if (!fileId) {
      this.history.set([]);
      return;
    }

    const filePath = this.files().find((file) => file.id === fileId)?.filePath;

    const cached = this.historyStore.get(fileId);
    if (cached) {
      this.history.set(cached);
      return;
    }

    this.historyStore
      .ensureLoaded(fileId, filePath)
      .then((history) => {
        if (this.files()[this.currentFileIndex()]?.id === fileId) {
          this.history.set(history);
        }
      })
      .catch((error) =>
        console.error('Failed to load history for file', fileId, error),
      );
  }

  /** Reveal a file in the OS file manager. */
  async revealInFinder(index: number): Promise<void> {
    const file = this.files()[index];
    if (!file?.filePath) {
      throw new Error('File has not been saved to disk yet.');
    }
    await this.appBridge.revealInFinder(file.filePath);
  }
}
