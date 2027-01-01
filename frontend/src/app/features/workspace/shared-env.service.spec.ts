import { describe, expect, it } from 'vitest';
import type { FileTab, SharedEnv } from '../../models/http.models';
import { isInside, withSharedEnv } from './shared-env.service';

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
