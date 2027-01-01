import type { FileTab } from '../../models/http.models';
import { generateFileId } from '../../utils/file-tab-utils';
import { basename } from '../../utils/path';

export type FileAction = 'rename' | 'duplicate' | 'move' | 'delete' | 'reveal' | 'newFile' | 'newFolder';
export interface MenuItem { action: FileAction; label: string; danger?: boolean; separated?: boolean }

const FILE_MENU: MenuItem[] = [
  { action: 'rename', label: 'Rename' },
  { action: 'duplicate', label: 'Duplicate' },
  { action: 'move', label: 'Move to folder…' },
  { action: 'reveal', label: 'Show in file manager', separated: true },
  { action: 'delete', label: 'Delete', danger: true, separated: true },
];
const FOLDER_MENU: MenuItem[] = [
  { action: 'newFile', label: 'New file here' },
  { action: 'newFolder', label: 'New folder' },
];

export function menuItems(kind: 'file' | 'folder'): MenuItem[] {
  return kind === 'file' ? FILE_MENU : FOLDER_MENU;
}

/** Keeps a menu of `count` items that opens at a point inside the window. */
export function menuPosition(x: number, y: number, count: number, viewport: { width: number; height: number }): { x: number; y: number } {
  const width = 210;
  const height = count * 38 + 40;
  const fit = (at: number, size: number, max: number) => Math.max(4, Math.min(at, max - size - 4));
  return { x: fit(x, width, viewport.width), y: fit(y, height, viewport.height) };
}

export interface GitMarker { letter: string; label: string }

const GIT_MARKERS: Record<string, GitMarker> = {
  modified: { letter: 'M', label: 'Modified' },
  added: { letter: 'A', label: 'Added' },
  untracked: { letter: 'U', label: 'Untracked' },
  deleted: { letter: 'D', label: 'Deleted' },
  renamed: { letter: 'R', label: 'Renamed' },
  conflicted: { letter: '!', label: 'Conflicted' },
};

/** The letter and words for a git status, or null for a file without changes. */
export function gitMarker(status: string | undefined): GitMarker | null {
  return status && Object.hasOwn(GIT_MARKERS, status) ? GIT_MARKERS[status] : null;
}

/** The folder of a file name relative to the workspace; '' at the top. */
export function parentFolder(name: string): string {
  return name.split('/').slice(0, -1).join('/');
}

export function joinFolder(folder: string, name: string): string {
  return folder ? `${folder}/${name.trim()}` : name.trim();
}

/** How much of a file name to select for renaming: everything before the extension. */
export function stemLength(fileName: string): number {
  const dot = fileName.lastIndexOf('.');
  return dot > 0 ? dot : fileName.length;
}

/**
 * Points the tabs of a file at its new path, so that saving does not bring the
 * old file back. With `to` null the file is gone: its tabs stay open as unsaved
 * files without a path. Returns the same array when no tab has the file.
 */
export function retargetTabs(files: FileTab[], from: string, to: string | null, newId: () => string = generateFileId): FileTab[] {
  if (!from || !files.some((f) => f.filePath === from)) return files;
  return files.map((f) => {
    if (f.filePath !== from) return f;
    if (to === null) return { ...f, filePath: undefined, id: newId(), savedContent: '' };
    return { ...f, filePath: to, id: to, name: basename(to) };
  });
}

/** Says where a deleted file went; the backend reports the path in the trash. */
export function trashMessage(name: string, trashedPath: string): string {
  return /[\\/]\.rawrequest-trash[\\/]/.test(trashedPath)
    ? `Moved ${name} to .rawrequest-trash in this folder`
    : `Moved ${name} to the Trash`;
}
