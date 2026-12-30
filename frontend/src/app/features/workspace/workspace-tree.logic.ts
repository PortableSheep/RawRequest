import type { Request } from '../../models/http.models';

export interface TreeRequest { index: number; name: string; method: string; url: string; group: string }
export interface TreeFile { path: string; name: string; requests: TreeRequest[] }

export type TreeRow =
  | { kind: 'folder'; id: string; depth: number; label: string; open: boolean }
  | { kind: 'file'; id: string; depth: number; label: string; open: boolean; path: string; count: number }
  | { kind: 'request'; id: string; depth: number; label: string; path: string; request: TreeRequest };

export function toTreeRequests(requests: Request[]): TreeRequest[] {
  return requests.flatMap((r, index) =>
    r.isMock ? [] : [{ index, name: r.name || r.title || '', method: (r.method || 'GET').toUpperCase(), url: r.url ?? '', group: r.group ?? '' }]);
}

/** Open tabs replace the saved version of their file, so unsaved requests show up. */
export function withOpenTabs(files: TreeFile[], tabs: Array<{ filePath?: string; requests: Request[] }>): TreeFile[] {
  const live = new Map(tabs.filter((t) => t.filePath).map((t) => [t.filePath!, t.requests]));
  return files.map((f) => (live.has(f.path) ? { ...f, requests: toTreeRequests(live.get(f.path)!) } : f));
}

interface Folder { folders: Map<string, Folder>; files: TreeFile[] }

/**
 * Lays the tree out as visible rows. `toggled` holds folders that were closed
 * and files that were opened. A query opens everything that matches.
 */
export function treeRows(files: TreeFile[], toggled: ReadonlySet<string>, query = ''): TreeRow[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const matches = (text: string) => words.every((w) => text.toLowerCase().includes(w));
  const root: Folder = { folders: new Map(), files: [] };
  for (const file of files) {
    const visible = matches(file.name) ? file.requests : file.requests.filter((r) => matches(`${file.name} ${r.method} ${r.group} ${r.name} ${r.url}`));
    if (words.length && !visible.length && !matches(file.name)) continue;
    let folder = root;
    for (const part of file.name.split('/').slice(0, -1)) {
      if (!folder.folders.has(part)) folder.folders.set(part, { folders: new Map(), files: [] });
      folder = folder.folders.get(part)!;
    }
    folder.files.push({ ...file, requests: visible });
  }

  const rows: TreeRow[] = [];
  const add = (folder: Folder, prefix: string, depth: number) => {
    for (const [label, child] of folder.folders) {
      const id = `${prefix}${label}/`;
      const open = !!words.length || !toggled.has(id);
      rows.push({ kind: 'folder', id, depth, label, open });
      if (open) add(child, id, depth + 1);
    }
    for (const file of folder.files) {
      const open = !!words.length || toggled.has(file.path);
      const label = file.name.slice(prefix.length).replace(/\.(http|rest)$/i, '');
      rows.push({ kind: 'file', id: file.path, depth, label, open, path: file.path, count: file.requests.length });
      if (!open) continue;
      for (const request of file.requests) {
        rows.push({ kind: 'request', id: `${file.path}#${request.index}`, depth: depth + 1, label: request.name || request.url, path: file.path, request });
      }
    }
  };
  add(root, '', 0);
  return rows;
}
