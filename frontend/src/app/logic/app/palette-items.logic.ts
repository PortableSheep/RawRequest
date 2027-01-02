import type { PaletteItem } from '../../components/command-palette/command-palette.logic';
import { toTreeRequests, type TreeFile, type TreeRequest, type WorkspaceRequestRef } from '../../features/workspace';
import type { FileTab } from '../../models/http.models';
import { envNamesOf } from '../../utils/shared-env';

export interface PaletteSources {
  tabs: FileTab[];
  currentIndex: number;
  currentEnv: string;
  /** Files of the sidebar folder. */
  folderFiles: TreeFile[];
  commands: Array<Pick<PaletteItem, 'title' | 'run' | 'hint'>>;
  goTo: (requestIndex: number, run: boolean) => void;
  openRequest: (ref: WorkspaceRequestRef, run: boolean) => void;
  openTab: (index: number) => void;
  openPath: (path: string) => void;
  setEnv: (env: string) => void;
}

/** Everything the palette can find; what is most used comes first. */
export function buildPaletteItems(s: PaletteSources): PaletteItem[] {
  const current = s.tabs[s.currentIndex];
  const openPaths = new Set(s.tabs.map((t) => t.filePath).filter(Boolean));
  const requestItem = (id: string, r: TreeRequest, place: string, go: (run: boolean) => void): PaletteItem => ({
    id,
    kind: 'request',
    method: r.method,
    title: r.name || r.url,
    detail: [place, r.group, r.name ? r.url : ''].filter(Boolean).join(' · '),
    run: () => go(true),
    open: () => go(false),
  });

  return [
    ...toTreeRequests(current?.requests ?? []).map((r) => requestItem(`here#${r.index}`, r, '', (run) => s.goTo(r.index, run))),
    ...envNamesOf(current)
      .filter((env) => env !== s.currentEnv)
      .map((env): PaletteItem => ({ id: `env:${env}`, kind: 'environment', title: `Use ${env}`, run: () => s.setEnv(env) })),
    ...s.commands.map((c): PaletteItem => ({ ...c, id: `command:${c.title}`, kind: 'command' })),
    ...s.tabs.flatMap((t, i): PaletteItem[] =>
      i === s.currentIndex ? [] : [{ id: `tab:${t.id}`, kind: 'file', title: t.displayName || t.name, detail: 'Open tab', run: () => s.openTab(i) }]),
    ...s.folderFiles
      .filter((f) => !openPaths.has(f.path))
      .map((f): PaletteItem => ({ id: `file:${f.path}`, kind: 'file', title: f.name, run: () => s.openPath(f.path) })),
    ...s.folderFiles
      .filter((f) => f.path !== current?.filePath)
      .flatMap((f) => f.requests.map((r) => requestItem(`${f.path}#${r.index}`, r, f.name, (run) => s.openRequest({ path: f.path, index: r.index }, run)))),
  ];
}
