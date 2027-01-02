import { Injectable, effect, inject, untracked } from '@angular/core';
import { APP_BRIDGE } from '../../services/app-bridge.contract';
import { WorkspaceStateService } from '../../services/workspace-state.service';
import type { FileTab, SharedEnv } from '../../models/http.models';
import { envNamesOf, sameSharedEnv } from '../../utils/shared-env';
import { WorkspaceFolderService } from './workspace-folder.service';

/** The tab with what its environment files now define, or the same tab if nothing changed. */
export function withSharedEnv(file: FileTab, shared: SharedEnv | undefined): FileTab {
  if (sameSharedEnv(file.shared, shared)) return file;
  const next: FileTab = { ...file, shared };
  const names = envNamesOf(next);
  if (!names.includes(next.selectedEnv ?? '')) next.selectedEnv = names[0] ?? '';
  return next;
}

/** True if root is the folder of path or one above it. */
export function isInside(root: string, path: string): boolean {
  if (!root) return false;
  const norm = (p: string) => p.replace(/\\/g, '/').replace(/\/+$/, '');
  return norm(path).startsWith(norm(root) + '/');
}

/**
 * Keeps the current tab's `shared` environments in step with the environment
 * files on disk: when the tab changes, when it is saved, when the sidebar
 * folder changes and when the window regains focus (they are usually edited
 * in another program).
 */
@Injectable({ providedIn: 'root' })
export class SharedEnvService {
  private readonly bridge = inject(APP_BRIDGE);
  private readonly ws = inject(WorkspaceStateService);
  private readonly folder = inject(WorkspaceFolderService);
  private latest = 0;

  constructor() {
    effect(() => {
      const file = this.ws.currentFileView();
      // Tracked so a save or a switch of tab or folder reloads.
      void [file.filePath, file.savedContent, this.folder.folder()];
      untracked(() => void this.reload());
    });
    if (typeof window !== 'undefined') {
      window.addEventListener('focus', () => void this.reload());
    }
  }

  async reload(): Promise<void> {
    const path = this.ws.currentFileView().filePath;
    if (!path) return;
    const id = ++this.latest;
    const root = isInside(this.folder.folder(), path) ? this.folder.folder() : '';
    let shared: SharedEnv | undefined;
    try {
      const found = await this.bridge.getWorkspaceEnv(path, root);
      // Kept even without environment files: the root is what stops a run from
      // reading environment files above the folder that is open.
      if (found && (found.files?.length || root)) {
        shared = {
          root,
          files: found.files ?? [],
          problems: found.problems ?? [],
          environments: found.environments ?? {},
          variables: found.variables ?? {},
        };
      }
    } catch {
      return; // keep what we had; the run itself reports unreadable files
    }
    if (id !== this.latest) return;
    const index = this.ws.files().findIndex((f) => f.filePath === path);
    if (index < 0) return;
    const current = this.ws.files()[index];
    const next = withSharedEnv(current, shared);
    if (next === current) return;
    this.ws.replaceFileAtIndex(index, next);
    // The selector and the editor read currentEnv, the run reads selectedEnv.
    if (index === this.ws.currentFileIndex() && (next.selectedEnv ?? '') !== this.ws.currentEnv()) {
      this.ws.currentEnv.set(next.selectedEnv ?? '');
    }
  }
}
