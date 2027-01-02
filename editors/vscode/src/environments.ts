import * as fs from 'node:fs';
import * as path from 'node:path';
import { ENV_VAR, splitLines } from './locator';

export const ENV_FILES = ['http-client.env.json', 'http-client.private.env.json', '_env.http'] as const;

/** Names declared by `@env.<name>.<key>` lines, in order of first appearance. */
export function scanEnvNames(text: string): string[] {
  const names: string[] = [];
  for (const raw of splitLines(text)) {
    const match = raw.trim().match(ENV_VAR);
    if (match && !names.includes(match[1])) names.push(match[1]);
  }
  return names;
}

/** Top-level keys of an `http-client.env.json` file, without `$shared`. */
export function envNamesFromJson(text: string): string[] {
  try {
    const data: unknown = JSON.parse(text.replace(/^\uFEFF/, ''));
    if (typeof data !== 'object' || data === null || Array.isArray(data)) return [];
    return Object.keys(data).filter((name) => !name.startsWith('$'));
  } catch {
    return [];
  }
}

/** The folder of a file and its parents, stopping at root (inclusive) when given. */
export function foldersUpTo(fileDir: string, root?: string): string[] {
  const start = path.resolve(fileDir);
  if (!root) return [start];
  const stop = path.resolve(root);
  const prefix = stop.endsWith(path.sep) ? stop : stop + path.sep;
  if (start !== stop && !start.startsWith(prefix)) return [start];
  const dirs: string[] = [];
  for (let dir = start; ; dir = path.dirname(dir)) {
    dirs.push(dir);
    if (dir === stop || path.dirname(dir) === dir) return dirs;
  }
}

export type ReadFile = (file: string) => string | undefined;

const readFromDisk: ReadFile = (file) => {
  try {
    return fs.readFileSync(file, 'utf8');
  } catch {
    return undefined;
  }
};

/**
 * Environment names for a document: those in its own text first, then those
 * in environment files in its folder and each parent up to the workspace folder.
 */
export function discoverEnvironments(
  text: string,
  filePath?: string,
  workspaceRoot?: string,
  read: ReadFile = readFromDisk
): string[] {
  const names = scanEnvNames(text);
  const add = (found: string[]) => {
    for (const name of found) if (!names.includes(name)) names.push(name);
  };
  if (!filePath) return names;
  for (const dir of foldersUpTo(path.dirname(filePath), workspaceRoot)) {
    for (const name of ENV_FILES) {
      const file = path.join(dir, name);
      if (path.resolve(file) === path.resolve(filePath)) continue;
      const content = read(file);
      if (content === undefined) continue;
      add(name.endsWith('.json') ? envNamesFromJson(content) : scanEnvNames(content));
    }
  }
  return names;
}
