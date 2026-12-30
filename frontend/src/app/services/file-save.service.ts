import { Injectable, inject } from '@angular/core';
import type { FileTab } from '../models/http.models';
import { WorkspaceStateService } from './workspace-state.service';
import { HttpService } from './http.service';
import { HistoryStoreService } from './history-store.service';
import { WorkspaceFacadeService } from './workspace-facade.service';
import { ToastService } from './toast.service';
import { APP_BRIDGE } from './app-bridge.contract';
import {
  buildFileAfterSave,
  buildFirstSaveDefaultName,
  buildSaveAsDefaultName,
  decideFirstSaveHistoryMigration,
  decideSaveAsHistoryMigration,
} from '../logic/app/file-save.logic';

export type SaveFileResult = 'saved' | 'cancelled' | 'error';

/** True when the error is just the user dismissing a native save dialog. */
export function isSaveDialogCancelled(err: any): boolean {
  const msg = String(err?.message || err || '');
  return msg.includes('no path selected') || msg.toLowerCase().includes('cancelled');
}

@Injectable({ providedIn: 'root' })
export class FileSaveService {
  private readonly state = inject(WorkspaceStateService);
  private readonly httpService = inject(HttpService);
  private readonly historyStore = inject(HistoryStoreService);
  private readonly workspace = inject(WorkspaceFacadeService);
  private readonly toast = inject(ToastService);
  private readonly appBridge = inject(APP_BRIDGE);

  async saveCurrentFile(): Promise<SaveFileResult> {
    return this.saveFileAtIndex(this.state.currentFileIndex());
  }

  async saveCurrentFileAs(): Promise<SaveFileResult> {
    const file = this.state.getCurrentFile();
    if (!file) return 'cancelled';

    try {
      const previousId = file.id;
      const previousPath = file.filePath;
      const defaultName = buildSaveAsDefaultName(file);
      const path = await this.appBridge.showSaveDialog(defaultName);
      if (!path || !path.length) {
        return 'cancelled';
      }

      await this.appBridge.saveFileContents(path, file.content);
      const updated = buildFileAfterSave(file, path);

      const idx = this.state.currentFileIndex();
      this.state.replaceFileAtIndex(idx, updated);
      this.httpService.saveFiles(this.state.files());

      try {
        const priorHistory = await this.httpService.loadHistory(previousId, previousPath);

        if (!previousPath || !previousPath.length) {
          try {
            await this.appBridge.migrateResponsesFromRunLocationToHttpFile(previousId, path);
          } catch (moveErr) {
            console.warn('Failed to migrate response files on Save As:', moveErr);
          }
        }

        const decision = decideSaveAsHistoryMigration({
          previousId,
          newId: updated.id,
          priorHistory,
          activeFileId: this.state.files()[this.state.currentFileIndex()]?.id,
        });
        this.historyStore.delete(decision.oldId);
        this.historyStore.set(decision.newId, decision.newHistory);
        if (decision.activeHistory) {
          this.state.history.set(decision.activeHistory);
        }
      } catch (historyErr) {
        console.warn('Failed to migrate history on Save As:', historyErr);
      }

      this.toast.success(`Saved as ${updated.name}`);
      return 'saved';
    } catch (err) {
      if (isSaveDialogCancelled(err)) {
        return 'cancelled';
      }
      console.error('Failed to save file as:', err);
      this.toast.error(`Failed to save file: ${(err as any)?.message || err}`);
      return 'error';
    }
  }

  /**
   * Save the file at the given tab index. Files already on disk are written
   * directly; unsaved tabs go through the native Save dialog.
   * Returns 'cancelled' when the user dismisses the dialog.
   */
  async saveFileAtIndex(index: number): Promise<SaveFileResult> {
    const file = this.state.files()[index];
    if (!file) return 'cancelled';

    try {
      if (file.filePath && file.filePath.length) {
        await this.appBridge.saveFileContents(file.filePath, file.content);
        this.state.replaceFileAtIndex(index, { ...file, savedContent: file.content });
        this.toast.success(`Saved ${file.displayName || file.name}`);
        return 'saved';
      }

      const previousId = file.id;
      const defaultName = buildFirstSaveDefaultName(file);
      const path = await this.appBridge.showSaveDialog(defaultName);
      if (!path || !path.length) {
        return 'cancelled';
      }
      await this.appBridge.saveFileContents(path, file.content);

      let priorHistory: any[] = [];
      try {
        priorHistory = await this.httpService.loadHistory(previousId);
      } catch (historyErr) {
        console.warn('Failed to load prior history on first save:', historyErr);
      }

      try {
        await this.appBridge.migrateResponsesFromRunLocationToHttpFile(previousId, path);
      } catch (moveErr) {
        console.warn('Failed to migrate response files on first save:', moveErr);
      }

      const updated = buildFileAfterSave(file, path);
      this.state.replaceFileAtIndex(index, updated);
      this.httpService.saveFiles(this.state.files());

      try {
        const decision = decideFirstSaveHistoryMigration({
          previousId,
          newId: updated.id,
          priorHistory,
          activeFileId: this.state.files()[this.state.currentFileIndex()]?.id,
        });

        if (decision.shouldMigrate) {
          this.historyStore.delete(decision.oldId);
          this.historyStore.set(decision.newId, decision.newHistory);
          if (decision.activeHistory) {
            this.state.history.set(decision.activeHistory);
          }
        }
      } catch (historyErr) {
        console.warn('Failed to migrate history on first save:', historyErr);
      }

      this.toast.success(`Saved as ${updated.name}`);
      return 'saved';
    } catch (err) {
      if (isSaveDialogCancelled(err)) {
        return 'cancelled';
      }
      console.error('Failed to save file:', err);
      this.toast.error(`Failed to save ${file.displayName || file.name || 'file'}: ${(err as any)?.message || err}`);
      return 'error';
    }
  }

  /** Save every dirty tab. Returns false if any save failed or was cancelled. */
  async saveAllDirty(): Promise<boolean> {
    const files = this.state.files();
    let allSaved = true;
    for (let i = 0; i < files.length; i++) {
      const file = files[i];
      if (!file) continue;
      const dirty = file.savedContent !== undefined && file.content !== file.savedContent;
      if (!dirty) continue;
      const result = await this.saveFileAtIndex(i);
      if (result !== 'saved') {
        allSaved = false;
      }
    }
    return allSaved;
  }
}
