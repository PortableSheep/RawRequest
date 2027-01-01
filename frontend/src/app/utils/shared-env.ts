import type { FileTab, SharedEnv } from '../models/http.models';

type Vars = { [key: string]: string };
type Envs = { [env: string]: Vars };

/**
 * Environments a file can use: its own `@env` lines over those from the
 * environment files around it (`http-client.env.json`, `_env.http`, ...).
 * The service resolves the real values when a request runs; these are for
 * the environment list, completion, hover and linting.
 */
export function effectiveEnvironments(file: Pick<FileTab, 'environments' | 'shared'> | undefined): Envs {
  const out: Envs = {};
  for (const source of [file?.shared?.environments, file?.environments]) {
    for (const [env, vars] of Object.entries(source ?? {})) {
      out[env] = { ...out[env], ...vars };
    }
  }
  return out;
}

export function effectiveVariables(file: Pick<FileTab, 'variables' | 'shared'> | undefined): Vars {
  return { ...file?.shared?.variables, ...file?.variables };
}

/** The file's own environments first, then the shared ones, without repeats. */
export function envNamesOf(file: Pick<FileTab, 'environments' | 'shared'> | undefined): string[] {
  return [...new Set([...Object.keys(file?.environments ?? {}), ...Object.keys(file?.shared?.environments ?? {})])];
}

export function sameSharedEnv(a: SharedEnv | undefined, b: SharedEnv | undefined): boolean {
  return JSON.stringify(a ?? null) === JSON.stringify(b ?? null);
}
