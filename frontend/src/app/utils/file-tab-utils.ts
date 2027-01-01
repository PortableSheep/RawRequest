import type { FileTab } from '../models/http.models';
import { envNamesOf } from './shared-env';

export function generateFileId(): string {
  if (typeof crypto !== 'undefined' && 'randomUUID' in crypto) {
    return crypto.randomUUID();
  }
  return `file-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
}

/**
 * A tab is dirty when its editor content differs from the last saved content.
 * Unsaved (untitled) tabs start with savedContent === content, so they only
 * become dirty once the user types something.
 */
export function isFileDirty(file: FileTab | null | undefined): boolean {
  if (!file) return false;
  return file.savedContent !== undefined && file.content !== file.savedContent;
}

export function normalizeFileTab(file: FileTab): FileTab {
  const envNames = envNamesOf(file);
  let selectedEnv = file.selectedEnv ?? '';

  if (selectedEnv && !envNames.includes(selectedEnv)) {
    selectedEnv = envNames[0] || '';
  } else if (!selectedEnv && envNames.length > 0) {
    selectedEnv = envNames[0];
  } else if (!envNames.length) {
    selectedEnv = '';
  }

  const id = file.filePath && file.filePath.length
    ? file.filePath
    : (file.id && file.id.length ? file.id : generateFileId());

  const displayName = file.displayName?.trim();

  return {
    ...file,
    id,
    selectedEnv,
    displayName: displayName || undefined,
    savedContent: file.savedContent ?? file.content
  };
}
