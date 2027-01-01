import { describe, expect, it } from 'vitest';
import { effectiveEnvironments, effectiveVariables, envNamesOf, sameSharedEnv } from './shared-env';

const shared = {
  root: '/w',
  files: ['/w/http-client.env.json'],
  problems: [],
  environments: { dev: { baseUrl: 'http://shared', token: 't' }, prod: { baseUrl: 'https://shared' } },
  variables: { company: 'acme', both: 'shared' },
};

describe('shared-env', () => {
  it('lets the file win over the environment files', () => {
    const file = { environments: { dev: { baseUrl: 'http://own' }, local: { baseUrl: 'http://l' } }, variables: { both: 'own' }, shared };
    expect(effectiveEnvironments(file)).toEqual({
      dev: { baseUrl: 'http://own', token: 't' },
      prod: { baseUrl: 'https://shared' },
      local: { baseUrl: 'http://l' },
    });
    expect(effectiveVariables(file)).toEqual({ company: 'acme', both: 'own' });
  });

  it('lists the file\'s environments first and each name once', () => {
    expect(envNamesOf({ environments: { local: {}, dev: {} }, shared })).toEqual(['local', 'dev', 'prod']);
  });

  it('works without environment files', () => {
    const file = { environments: { dev: { a: '1' } }, variables: { v: '1' } };
    expect(effectiveEnvironments(file)).toEqual({ dev: { a: '1' } });
    expect(effectiveVariables(file)).toEqual({ v: '1' });
    expect(envNamesOf(undefined)).toEqual([]);
  });

  it('does not modify its inputs', () => {
    const file = { environments: { dev: { baseUrl: 'http://own' } }, variables: {}, shared };
    effectiveEnvironments(file);
    expect(shared.environments.dev.baseUrl).toBe('http://shared');
    expect(file.environments.dev).toEqual({ baseUrl: 'http://own' });
  });

  it('compares by content', () => {
    expect(sameSharedEnv(shared, structuredClone(shared))).toBe(true);
    expect(sameSharedEnv(shared, { ...shared, variables: {} })).toBe(false);
    expect(sameSharedEnv(undefined, undefined)).toBe(true);
  });
});
