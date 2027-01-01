import { execFile } from 'node:child_process';
import * as path from 'node:path';

// Everything that talks to the rawrequest binary, free of any VS Code API so
// it can be tested with a fake process.

export const INSTALL_HINT =
  'Install RawRequest (macOS: `brew tap portablesheep/rawrequest https://github.com/portablesheep/homebrew-rawrequest && brew install --cask rawrequest`; ' +
  'other systems: https://github.com/portablesheep/RawRequest#quick-install) or set "rawrequest.path" to the full path of the binary.';

export interface ProcessResult {
  stdout: string;
  stderr: string;
  /** Exit code; null when the process could not be started or was killed. */
  code: number | null;
  /** Set when the process could not be started (for example ENOENT). */
  errorCode?: string;
  timedOut?: boolean;
  cancelled?: boolean;
}

export interface ExecOptions {
  cwd?: string;
  timeoutMs?: number;
  signal?: AbortSignal;
}

export type Exec = (binary: string, args: string[], options?: ExecOptions) => Promise<ProcessResult>;

/** Runs the binary without a shell, so file names need no quoting. */
export const nodeExec: Exec = (binary, args, options = {}) =>
  new Promise((resolve) => {
    execFile(
      binary,
      args,
      {
        cwd: options.cwd,
        timeout: options.timeoutMs,
        signal: options.signal,
        maxBuffer: 256 * 1024 * 1024,
        windowsHide: true,
        encoding: 'utf8',
      },
      (error, stdout, stderr) => {
        const result: ProcessResult = { stdout: stdout ?? '', stderr: stderr ?? '', code: 0 };
        if (error) {
          const e = error as NodeJS.ErrnoException & { killed?: boolean; code?: string | number };
          if (typeof e.code === 'number') {
            result.code = e.code;
          } else {
            result.code = null;
            if (e.name === 'AbortError' || e.code === 'ABORT_ERR') result.cancelled = true;
            else if (e.killed) result.timedOut = true;
            else result.errorCode = typeof e.code === 'string' ? e.code : 'UNKNOWN';
          }
        }
        resolve(result);
      }
    );
  });

export class BinaryNotFoundError extends Error {
  constructor(readonly binary: string) {
    super(`RawRequest: cannot run "${binary}". ${INSTALL_HINT}`);
    this.name = 'BinaryNotFoundError';
  }
}

export class CliError extends Error {
  constructor(message: string, readonly result?: ProcessResult) {
    super(message);
    this.name = 'CliError';
  }
}

function assertStarted(binary: string, result: ProcessResult): void {
  if (result.errorCode === 'ENOENT' || result.errorCode === 'EACCES') throw new BinaryNotFoundError(binary);
  if (result.errorCode) throw new CliError(`RawRequest: could not start "${binary}" (${result.errorCode}).`, result);
}

// ---- run -------------------------------------------------------------------

export interface RunRequest {
  file: string;
  /** 1-based position among all requests in the file; omit to run the whole file. */
  index?: number;
  /** Environment name; empty leaves the choice to the CLI. */
  environment?: string;
  /** Top folder to search for environment files; the VS Code workspace folder. */
  root?: string;
}

export function buildRunArgs({ file, index, environment, root }: RunRequest): string[] {
  const args = ['run', file];
  if (index !== undefined) {
    if (!Number.isInteger(index) || index < 1) throw new RangeError(`invalid request index: ${index}`);
    args.push('--index', String(index));
  }
  if (environment) args.push('-e', environment);
  if (root) args.push('--root', root);
  args.push('-o', 'json');
  return args;
}

export interface Timing {
  dnsLookup: number;
  tcpConnect: number;
  tlsHandshake: number;
  timeToFirstByte: number;
  contentTransfer: number;
  total: number;
}

export interface Assertion {
  passed: boolean;
  message: string;
  stage: string;
}

export interface ScriptLog {
  timestamp?: string;
  level: string;
  source?: string;
  message: string;
}

export interface RunResult {
  requestName: string;
  method: string;
  url: string;
  status: number;
  statusText: string;
  headers: Record<string, string>;
  body: string;
  responseTime: number;
  timing: Timing;
  size: number;
  error?: string;
  skipped?: boolean;
  cancelled?: boolean;
  warnings: string[];
  assertions: Assertion[];
  scriptLogs: ScriptLog[];
  isBinary: boolean;
  contentType: string;
}

const record = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);
const str = (v: unknown, fallback = ''): string => (typeof v === 'string' ? v : v == null ? fallback : String(v));
const num = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) ? v : 0);

function normalizeResult(raw: unknown): RunResult {
  if (!record(raw)) throw new CliError('RawRequest: a result in the output is not an object.');
  const timing = record(raw.timing) ? raw.timing : {};
  const headers: Record<string, string> = {};
  if (record(raw.headers)) {
    for (const [key, value] of Object.entries(raw.headers)) {
      headers[key] = Array.isArray(value) ? value.map((v) => str(v)).join('\n') : str(value);
    }
  }
  const result: RunResult = {
    requestName: str(raw.requestName),
    method: str(raw.method),
    url: str(raw.url),
    status: num(raw.status),
    statusText: str(raw.statusText),
    headers,
    body: str(raw.body),
    responseTime: num(raw.responseTime),
    timing: {
      dnsLookup: num(timing.dnsLookup),
      tcpConnect: num(timing.tcpConnect),
      tlsHandshake: num(timing.tlsHandshake),
      timeToFirstByte: num(timing.timeToFirstByte),
      contentTransfer: num(timing.contentTransfer),
      total: num(timing.total),
    },
    size: num(raw.size),
    warnings: Array.isArray(raw.warnings) ? raw.warnings.map((w) => str(w)) : [],
    assertions: Array.isArray(raw.assertions)
      ? raw.assertions.filter(record).map((a) => ({
          passed: a.passed === true,
          message: str(a.message),
          stage: str(a.stage),
        }))
      : [],
    scriptLogs: Array.isArray(raw.scriptLogs)
      ? raw.scriptLogs.map((entry) =>
          record(entry)
            ? {
                timestamp: str(entry.timestamp) || undefined,
                level: str(entry.level, 'info') || 'info',
                source: str(entry.source) || undefined,
                message: str(entry.message),
              }
            : { level: 'info', message: str(entry) }
        )
      : [],
    isBinary: raw.isBinary === true,
    contentType: str(raw.contentType),
  };
  if (raw.error) result.error = str(raw.error);
  if (raw.skipped === true) result.skipped = true;
  if (raw.cancelled === true) result.cancelled = true;
  if (!result.contentType) {
    const key = Object.keys(headers).find((k) => k.toLowerCase() === 'content-type');
    if (key) result.contentType = headers[key];
  }
  return result;
}

/**
 * Reads `rawrequest run -o json` output: one result object, an array of them
 * (a chain, dependencies first), or the per-file form `[{file, results}]`
 * that the CLI prints when several files ran.
 */
export function parseRunOutput(stdout: string): RunResult[] {
  const text = stdout.trim();
  if (!text) throw new CliError('RawRequest printed no output.');
  let data: unknown;
  try {
    data = JSON.parse(text);
  } catch {
    throw new CliError('RawRequest printed output that is not JSON.');
  }
  const flatten = (value: unknown): unknown[] => {
    if (Array.isArray(value)) return value.flatMap(flatten);
    if (record(value) && Array.isArray(value.results) && !('status' in value)) return value.results;
    return [value];
  };
  return flatten(data).map(normalizeResult);
}

export function resultFailed(result: RunResult): boolean {
  return !!result.error || result.assertions.some((a) => !a.passed);
}

/** The last line the CLI wrote to stderr, without its "Error: " prefix. */
export function stderrMessage(stderr: string): string {
  const lines = stderr.split(/\r?\n/).map((l) => l.trim()).filter(Boolean);
  const line = lines.find((l) => /^error:/i.test(l)) ?? lines[lines.length - 1] ?? '';
  return line.replace(/^error:\s*/i, '');
}

export async function runRequests(
  exec: Exec,
  binary: string,
  request: RunRequest,
  options: ExecOptions = {}
): Promise<RunResult[]> {
  const result = await exec(binary, buildRunArgs(request), options);
  assertStarted(binary, result);
  if (result.cancelled) throw new CliError('RawRequest: the run was cancelled.', result);
  if (result.timedOut) throw new CliError('RawRequest: the run timed out and was stopped.', result);
  // Exit code 1 with JSON on stdout is a failed request or assertion, not a broken run.
  if (result.stdout.trim()) {
    try {
      return parseRunOutput(result.stdout);
    } catch (error) {
      if (result.code === 0) throw error;
    }
  }
  const message = stderrMessage(result.stderr);
  const hint =
    /flag provided but not defined:? -?-index/i.test(result.stderr)
      ? ' This rawrequest binary is too old to run a single request by position; please update it.'
      : '';
  const text = (message || `the run failed with exit code ${result.code}`).replace(/\.+$/, '');
  throw new CliError(`RawRequest: ${text}.${hint}`, result);
}

// ---- lint ------------------------------------------------------------------

export type LintSeverity = 'error' | 'warning';

export interface LintIssue {
  file: string;
  /** 1-based, as the CLI prints them. */
  line: number;
  column: number;
  endLine: number;
  endColumn: number;
  severity: LintSeverity;
  message: string;
  /** Rule id such as "unknown-variable", when the CLI gives one. */
  code?: string;
}

/** A range with 0-based lines and characters, as VS Code wants it. */
export interface LintDiagnostic {
  startLine: number;
  startCharacter: number;
  endLine: number;
  endCharacter: number;
  severity: LintSeverity;
  message: string;
  code?: string;
}

export function buildLintArgs(file: string, root?: string): string[] {
  return root ? ['lint', file, '--json', '--root', root] : ['lint', file, '--json'];
}

/** Returns null when the output is not the JSON array `rawrequest lint --json` prints. */
export function parseLintOutput(stdout: string): LintIssue[] | null {
  const text = stdout.trim();
  if (!text) return null;
  let data: unknown;
  try {
    data = JSON.parse(text);
  } catch {
    return null;
  }
  if (data === null) return []; // Go prints null for an empty slice
  if (!Array.isArray(data)) return null;
  return data.filter(record).map((item) => {
    const line = Math.max(1, Math.trunc(num(item.line)) || 1);
    const column = Math.max(1, Math.trunc(num(item.column)) || 1);
    const issue: LintIssue = {
      file: str(item.file),
      line,
      column,
      endLine: Math.trunc(num(item.endLine)),
      endColumn: Math.trunc(num(item.endColumn)),
      severity: item.severity === 'warning' ? 'warning' : 'error',
      message: str(item.message),
    };
    if (item.code) issue.code = str(item.code);
    return issue;
  });
}

/** Keeps the issues that belong to file; the CLI may name paths relative to cwd. */
export function issuesForFile(issues: LintIssue[], file: string, cwd = process.cwd()): LintIssue[] {
  const wanted = path.resolve(cwd, file);
  return issues.filter((issue) => !issue.file || path.resolve(cwd, issue.file) === wanted);
}

/**
 * Converts the CLI's 1-based positions to 0-based ranges. An issue without a
 * usable end covers the rest of its line; lineLength says how long that is.
 */
export function toDiagnostics(issues: LintIssue[], lineLength: (line: number) => number = () => 0): LintDiagnostic[] {
  return issues.map((issue) => {
    const startLine = issue.line - 1;
    const startCharacter = issue.column - 1;
    let endLine = issue.endLine >= issue.line ? issue.endLine - 1 : startLine;
    let endCharacter = issue.endColumn >= 1 ? issue.endColumn - 1 : -1;
    if (endLine === startLine && endCharacter <= startCharacter) {
      endCharacter = Math.max(lineLength(startLine), startCharacter + 1);
    } else if (endCharacter < 0) {
      endCharacter = lineLength(endLine);
    }
    const diagnostic: LintDiagnostic = { startLine, startCharacter, endLine, endCharacter, severity: issue.severity, message: issue.message };
    if (issue.code) diagnostic.code = issue.code;
    return diagnostic;
  });
}

/** Whether `rawrequest help` mentions a command, so older binaries are never asked to run it. */
export function helpListsCommand(help: string, command: string): boolean {
  return new RegExp(`^\\s*rawrequest\\s+${command}\\b`, 'm').test(help);
}

export async function supportsLint(exec: Exec, binary: string): Promise<boolean> {
  const result = await exec(binary, ['help'], { timeoutMs: 10_000 });
  assertStarted(binary, result);
  return helpListsCommand(`${result.stdout}\n${result.stderr}`, 'lint');
}

/** Returns null when the binary has no usable lint command. */
export async function lintFile(
  exec: Exec,
  binary: string,
  file: string,
  options: ExecOptions = {},
  root?: string
): Promise<LintIssue[] | null> {
  const result = await exec(binary, buildLintArgs(file, root), options);
  assertStarted(binary, result);
  if (result.code !== 0 && result.code !== 1) return null;
  return parseLintOutput(result.stdout);
}

// ---- envs ------------------------------------------------------------------

/** Reads the names out of `rawrequest envs <file>`, which prints "  name:" headings. */
export function parseEnvsOutput(stdout: string): string[] {
  const names: string[] = [];
  for (const line of stdout.split(/\r?\n/)) {
    const match = line.match(/^ {2}(\S[^:]*):\s*$/);
    if (match && !names.includes(match[1])) names.push(match[1]);
  }
  return names;
}

// ---- unsaved documents -----------------------------------------------------

/** Where the unsaved text of a file is written so relative paths in it still resolve. */
export function tempPathFor(file: string): string {
  const ext = path.extname(file) || '.http';
  const base = path.basename(file, path.extname(file));
  return path.join(path.dirname(file), `.${base}.rawrequest-unsaved${ext}`);
}
