import type { FileTab } from '../../models/http.models';
import { effectiveEnvironments, effectiveVariables } from '../../utils/shared-env';

export function getActiveEnvNameForFile(file: FileTab | undefined, currentEnv: string): string {
  if (file?.selectedEnv && file.selectedEnv.length) {
    return file.selectedEnv;
  }

  const env = currentEnv;
  return env && env.length ? env : 'default';
}

export function getCombinedVariablesForFile(
  file: FileTab | undefined,
  currentEnv: string
): { [key: string]: string } {
  if (!file) {
    return {};
  }

  const variables: { [key: string]: string } = effectiveVariables(file);
  const activeEnvName = getActiveEnvNameForFile(file, currentEnv);
  const envVars = activeEnvName ? (effectiveEnvironments(file)[activeEnvName] || {}) : {};
  Object.assign(variables, envVars, file.sessionVariables);
  return variables;
}

/**
 * Fills in known variables for display. Secrets, generated values and
 * response references stay as placeholders; only the service resolves those.
 */
export function previewText(text: string, variables: { [key: string]: string }): string {
  let result = text;
  for (let depth = 0; depth < 5; depth++) {
    const next = result.replace(/\{\{\s*([\w.-]+)\s*\}\}/g, (match, key: string) =>
      Object.hasOwn(variables, key) ? variables[key] : match);
    if (next === result) break;
    result = next;
  }
  return result;
}
