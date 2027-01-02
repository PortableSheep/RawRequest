import * as path from 'node:path';
import { describe, expect, it } from 'vitest';
import { discoverEnvironments, envNamesFromJson, foldersUpTo, scanEnvNames } from '../src/environments';

describe('scanEnvNames', () => {
  it('lists names in order of first appearance', () => {
    const text = '@env.dev.token abc\n@env.pre-prod.api-key = k=v\n  @env.dev.url=http://x\n@envx.no.pe 1\n@env.bad\n@name x\n';
    expect(scanEnvNames(text)).toEqual(['dev', 'pre-prod']);
  });

  it('handles CRLF', () => {
    expect(scanEnvNames('@env.a.k 1\r\n@env.b.k 2\r\n')).toEqual(['a', 'b']);
  });
});

describe('envNamesFromJson', () => {
  it('returns the top-level keys without $shared', () => {
    expect(envNamesFromJson('{"$shared":{"a":1},"dev":{"a":2},"prod":{}}')).toEqual(['dev', 'prod']);
  });

  it('returns nothing for broken or unexpected content', () => {
    expect(envNamesFromJson('{nope')).toEqual([]);
    expect(envNamesFromJson('[1,2]')).toEqual([]);
    expect(envNamesFromJson('null')).toEqual([]);
  });
});

describe('foldersUpTo', () => {
  const root = path.resolve('/w');
  it('walks from the file folder up to the workspace folder', () => {
    expect(foldersUpTo(path.join(root, 'api', 'users'), root)).toEqual([
      path.join(root, 'api', 'users'),
      path.join(root, 'api'),
      root,
    ]);
    expect(foldersUpTo(root, root)).toEqual([root]);
  });

  it('stays in the file folder without a workspace, or when the file is outside it', () => {
    expect(foldersUpTo(path.join(root, 'api'))).toEqual([path.join(root, 'api')]);
    expect(foldersUpTo(path.resolve('/elsewhere/api'), root)).toEqual([path.resolve('/elsewhere/api')]);
    expect(foldersUpTo(path.resolve('/w2/api'), root)).toEqual([path.resolve('/w2/api')]);
  });
});

describe('discoverEnvironments', () => {
  const root = path.resolve('/w');
  const file = path.join(root, 'api', 'users', 'list.http');
  const files: Record<string, string> = {
    [path.join(root, 'api', 'users', 'http-client.env.json')]: '{"dev":{},"staging":{}}',
    [path.join(root, 'api', 'http-client.private.env.json')]: '{"dev":{"token":"t"},"local":{}}',
    [path.join(root, '_env.http')]: '@env.prod.baseUrl https://x\n@env.dev.baseUrl http://x\n',
    [path.join(path.dirname(root), 'http-client.env.json')]: '{"outside":{}}',
  };
  const read = (name: string) => files[name];

  it('merges the document with environment files up to the workspace folder', () => {
    expect(discoverEnvironments('@env.mine.k v\n@env.dev.k v\n', file, root, read)).toEqual([
      'mine', 'dev', 'staging', 'local', 'prod',
    ]);
  });

  it('does not look above the workspace folder', () => {
    expect(discoverEnvironments('', file, root, read)).not.toContain('outside');
  });

  it('only scans the text of a document that has no file', () => {
    expect(discoverEnvironments('@env.a.k v', undefined, root, read)).toEqual(['a']);
  });

  it('does not read the document itself a second time from disk', () => {
    const envFile = path.join(root, '_env.http');
    const seen: string[] = [];
    discoverEnvironments('@env.live.k v', envFile, root, (name) => (seen.push(name), files[name]));
    expect(seen).not.toContain(envFile);
  });
});
