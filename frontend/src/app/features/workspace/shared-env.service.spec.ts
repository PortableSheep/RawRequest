import { describe, expect, it } from 'vitest';
import type { FileTab, SharedEnv } from '../../models/http.models';
import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { APP_BRIDGE } from '../../services/app-bridge.contract';
import { WorkspaceStateService } from '../../services/workspace-state.service';
import { WorkspaceFolderService } from './workspace-folder.service';
import { SharedEnvService, isInside, withSharedEnv } from './shared-env.service';

const tab = (over: Partial<FileTab> = {}): FileTab => ({
  id: 'a', name: 'a.http', content: '', requests: [], environments: {}, variables: {}, responseData: {}, groups: [], selectedEnv: '', ...over,
});
const shared = (envs: SharedEnv['environments']): SharedEnv => ({ root: '/w', files: ['/w/http-client.env.json'], problems: [], environments: envs, variables: {} });

describe('withSharedEnv', () => {
  it('selects the first shared environment for a file that has none of its own', () => {
    expect(withSharedEnv(tab(), shared({ dev: {}, prod: {} })).selectedEnv).toBe('dev');
  });

  it('keeps a selection that still exists', () => {
    expect(withSharedEnv(tab({ selectedEnv: 'prod' }), shared({ dev: {}, prod: {} })).selectedEnv).toBe('prod');
  });

  it('moves off an environment that was removed from the files', () => {
    const before = withSharedEnv(tab({ environments: { local: {} }, selectedEnv: 'prod' }), shared({ prod: {} }));
    expect(before.selectedEnv).toBe('prod');
    expect(withSharedEnv(before, undefined).selectedEnv).toBe('local');
  });

  it('returns the same tab when nothing changed, so nothing is saved again', () => {
    const file = withSharedEnv(tab(), shared({ dev: { a: '1' } }));
    expect(withSharedEnv(file, shared({ dev: { a: '1' } }))).toBe(file);
  });
});

describe('isInside', () => {
  it('accepts files below the folder only', () => {
    expect(isInside('/w/api', '/w/api/a.http')).toBe(true);
    expect(isInside('/w/api/', '/w/api/orders/a.http')).toBe(true);
    expect(isInside('/w/api', '/w/api-old/a.http')).toBe(false);
    expect(isInside('', '/w/api/a.http')).toBe(false);
    expect(isInside('C:\\w', 'C:\\w\\a.http')).toBe(true);
  });
});

describe('SharedEnvService.reload', () => {
  function setup(found: { files?: string[]; environments?: SharedEnv['environments'] }, file: Partial<FileTab> = {}) {
    const files = signal<FileTab[]>([tab({ filePath: '/w/api/a.http', ...file })]);
    const ws = {
      files,
      currentFileIndex: signal(0),
      currentEnv: signal(file.selectedEnv ?? ''),
      currentFileView: () => files()[0],
      replaceFileAtIndex: (index: number, next: FileTab) => files.update((all) => all.map((f, i) => (i === index ? next : f))),
    };
    TestBed.resetTestingModule();
    TestBed.configureTestingModule({
      providers: [
        { provide: APP_BRIDGE, useValue: { getWorkspaceEnv: async () => found } },
        { provide: WorkspaceStateService, useValue: ws },
        { provide: WorkspaceFolderService, useValue: { folder: signal('/w/api') } },
      ],
    });
    return { service: TestBed.inject(SharedEnvService), ws };
  }

  it('keeps the folder as the root when it holds no environment files', async () => {
    // Without the root, a run would read environment files above the folder.
    const { service, ws } = setup({ files: [] });
    await service.reload();
    expect(ws.files()[0].shared?.root).toBe('/w/api');
    expect(ws.files()[0].shared?.files).toEqual([]);
  });

  it('moves the visible environment along with the one a run will use', async () => {
    const { service, ws } = setup({ files: ['/w/api/http-client.env.json'], environments: { dev: {} } });
    await service.reload();
    expect(ws.files()[0].selectedEnv).toBe('dev');
    expect(ws.currentEnv()).toBe('dev');
  });
});
