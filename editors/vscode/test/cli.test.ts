import { describe, expect, it } from 'vitest';
import {
  BinaryNotFoundError,
  CliError,
  buildLintArgs,
  buildRunArgs,
  helpListsCommand,
  issuesForFile,
  lintFile,
  nodeExec,
  parseEnvsOutput,
  parseLintOutput,
  parseRunOutput,
  resultFailed,
  runRequests,
  stderrMessage,
  supportsLint,
  tempPathFor,
  toDiagnostics,
  type Exec,
  type ProcessResult,
} from '../src/cli';
import * as path from 'node:path';

const ok = (stdout: string, code = 0, stderr = ''): ProcessResult => ({ stdout, stderr, code });

/** A fake process that records how it was called. */
function fake(result: ProcessResult) {
  const calls: Array<{ binary: string; args: string[]; cwd?: string }> = [];
  const exec: Exec = async (binary, args, options) => {
    calls.push({ binary, args, cwd: options?.cwd });
    return result;
  };
  return { exec, calls };
}

const single = {
  requestName: 'login',
  method: 'POST',
  url: 'https://x.test/login',
  status: 200,
  statusText: '200 OK',
  headers: { 'Content-Type': 'application/json' },
  body: '{"token":"abc"}',
  responseTime: 42,
  timing: { dnsLookup: 1, tcpConnect: 2, tlsHandshake: 3, timeToFirstByte: 30, contentTransfer: 6, total: 42 },
  size: 15,
  assertions: [{ passed: true, message: 'status is 200', stage: 'post' }],
  scriptLogs: [{ timestamp: 't', level: 'info', source: 'post', message: 'hello' }],
};

describe('buildRunArgs', () => {
  it('runs one request by position with an environment', () => {
    expect(buildRunArgs({ file: '/w/api.http', index: 3, environment: 'staging' })).toEqual([
      'run', '/w/api.http', '--index', '3', '-e', 'staging', '-o', 'json',
    ]);
  });

  it('leaves out -e when no environment is chosen', () => {
    expect(buildRunArgs({ file: 'a.http', index: 1, environment: '' })).toEqual(['run', 'a.http', '--index', '1', '-o', 'json']);
  });

  it('runs the whole file without --index', () => {
    expect(buildRunArgs({ file: 'a.http', environment: 'dev' })).toEqual(['run', 'a.http', '-e', 'dev', '-o', 'json']);
  });

  it('passes odd file names through as one argument', () => {
    const file = '/w/my api/it\'s "quoted" & $HOME.http';
    expect(buildRunArgs({ file, index: 1 })[1]).toBe(file);
  });

  it('rejects positions that are not 1-based integers', () => {
    expect(() => buildRunArgs({ file: 'a.http', index: 0 })).toThrow(RangeError);
    expect(() => buildRunArgs({ file: 'a.http', index: 1.5 })).toThrow(RangeError);
  });
});

describe('parseRunOutput', () => {
  it('reads a single result object', () => {
    const results = parseRunOutput(JSON.stringify(single, null, 2));
    expect(results).toHaveLength(1);
    expect(results[0]).toMatchObject({
      requestName: 'login',
      status: 200,
      body: '{"token":"abc"}',
      contentType: 'application/json',
      isBinary: false,
      warnings: [],
    });
    expect(results[0].timing.total).toBe(42);
    expect(results[0].assertions).toEqual([{ passed: true, message: 'status is 200', stage: 'post' }]);
    expect(results[0].scriptLogs[0].message).toBe('hello');
  });

  it('reads an array for a chain, dependencies first', () => {
    const results = parseRunOutput(JSON.stringify([single, { ...single, requestName: 'profile', status: 404 }]));
    expect(results.map((r) => r.requestName)).toEqual(['login', 'profile']);
    expect(results[1].status).toBe(404);
  });

  it('reads the per-file form', () => {
    const results = parseRunOutput(JSON.stringify([{ file: 'a.http', results: [single, single] }]));
    expect(results).toHaveLength(2);
  });

  it('fills in what a result leaves out', () => {
    const [result] = parseRunOutput('{"method":"GET","url":"/x","error":"connection refused","skipped":true}');
    expect(result).toMatchObject({
      requestName: '',
      status: 0,
      headers: {},
      body: '',
      size: 0,
      error: 'connection refused',
      skipped: true,
      assertions: [],
      scriptLogs: [],
    });
    expect(result.timing).toEqual({ dnsLookup: 0, tcpConnect: 0, tlsHandshake: 0, timeToFirstByte: 0, contentTransfer: 0, total: 0 });
  });

  it('tolerates null lists and wrong types', () => {
    const [result] = parseRunOutput('{"status":"200","headers":{"A":["1","2"],"B":5},"assertions":null,"scriptLogs":["plain"],"warnings":null}');
    expect(result.status).toBe(0);
    expect(result.headers).toEqual({ A: '1\n2', B: '5' });
    expect(result.scriptLogs).toEqual([{ level: 'info', message: 'plain' }]);
  });

  it('rejects empty and non-JSON output', () => {
    expect(() => parseRunOutput('  \n')).toThrow(CliError);
    expect(() => parseRunOutput('Error: no requests found')).toThrow(CliError);
    expect(() => parseRunOutput('[1]')).toThrow(CliError);
  });

  it('knows a failed result', () => {
    const [passed] = parseRunOutput(JSON.stringify(single));
    const [failed] = parseRunOutput(JSON.stringify({ ...single, assertions: [{ passed: false, message: 'no', stage: 'post' }] }));
    expect(resultFailed(passed)).toBe(false);
    expect(resultFailed(failed)).toBe(true);
  });
});

describe('runRequests', () => {
  it('calls the binary with the run arguments and the working folder', async () => {
    const { exec, calls } = fake(ok(JSON.stringify(single)));
    const results = await runRequests(exec, '/opt/rawrequest', { file: '/w/a.http', index: 2, environment: 'dev' }, { cwd: '/w' });
    expect(calls).toEqual([
      { binary: '/opt/rawrequest', args: ['run', '/w/a.http', '--index', '2', '-e', 'dev', '-o', 'json'], cwd: '/w' },
    ]);
    expect(results[0].requestName).toBe('login');
  });

  it('returns results when the exit code is 1 because a test failed', async () => {
    const failing = { ...single, assertions: [{ passed: false, message: 'expected 201', stage: 'post' }] };
    const { exec } = fake(ok(JSON.stringify([single, failing]), 1, 'some stderr'));
    const results = await runRequests(exec, 'rawrequest', { file: 'a.http', index: 2 });
    expect(results).toHaveLength(2);
    expect(resultFailed(results[1])).toBe(true);
  });

  it('reports the CLI error when there is no JSON', async () => {
    const { exec } = fake(ok('', 1, 'Error: no requests found matching index 9\n'));
    await expect(runRequests(exec, 'rawrequest', { file: 'a.http', index: 9 })).rejects.toThrow(
      'RawRequest: no requests found matching index 9.'
    );
  });

  it('does not double the full stop of a CLI message', async () => {
    const { exec } = fake(ok('', 1, 'Error: a.http has 3 request(s); there is no number 99.\n'));
    await expect(runRequests(exec, 'rawrequest', { file: 'a.http', index: 99 })).rejects.toThrow(
      /^RawRequest: a\.http has 3 request\(s\); there is no number 99\.$/
    );
  });

  it('says so when the binary is too old for --index', async () => {
    const { exec } = fake(ok('', 2, 'flag provided but not defined: -index\nUsage of rawrequest:\n'));
    await expect(runRequests(exec, 'rawrequest', { file: 'a.http', index: 1 })).rejects.toThrow(/too old/);
  });

  it('gives an install hint when the binary is missing', async () => {
    const { exec } = fake({ stdout: '', stderr: '', code: null, errorCode: 'ENOENT' });
    const error = await runRequests(exec, 'rawrequest', { file: 'a.http' }).catch((e) => e);
    expect(error).toBeInstanceOf(BinaryNotFoundError);
    expect(error.message).toContain('cannot run "rawrequest"');
    expect(error.message).toContain('rawrequest.path');
    expect(error.message).toContain('brew');
  });

  it('reports timeouts and cancellation', async () => {
    await expect(runRequests(fake({ stdout: '', stderr: '', code: null, timedOut: true }).exec, 'r', { file: 'a' })).rejects.toThrow(/timed out/);
    await expect(runRequests(fake({ stdout: '', stderr: '', code: null, cancelled: true }).exec, 'r', { file: 'a' })).rejects.toThrow(/cancelled/);
  });
});

describe('nodeExec', () => {
  it('captures output and exit code of a real process', async () => {
    const result = await nodeExec(process.execPath, ['-e', 'console.log("out"); console.error("err"); process.exit(1)']);
    expect(result).toMatchObject({ stdout: 'out\n', stderr: 'err\n', code: 1 });
    expect(result.errorCode).toBeUndefined();
  });

  it('reports a missing binary as ENOENT', async () => {
    const result = await nodeExec(path.join(__dirname, 'no-such-binary-here'), ['help']);
    expect(result).toMatchObject({ code: null, errorCode: 'ENOENT' });
  });

  it('reports a timeout', async () => {
    const result = await nodeExec(process.execPath, ['-e', 'setTimeout(() => {}, 10000)'], { timeoutMs: 200 });
    expect(result).toMatchObject({ code: null, timedOut: true });
  });

  it('reports cancellation', async () => {
    const controller = new AbortController();
    const pending = nodeExec(process.execPath, ['-e', 'setTimeout(() => {}, 10000)'], { signal: controller.signal });
    setTimeout(() => controller.abort(), 100);
    expect(await pending).toMatchObject({ code: null, cancelled: true });
  });
});

describe('lint', () => {
  const issues = [
    { file: 'a.http', line: 3, column: 5, endLine: 3, endColumn: 12, severity: 'error', message: 'unknown variable "x"' },
    { file: 'a.http', line: 7, column: 1, endLine: 8, endColumn: 4, severity: 'warning', message: 'duplicate name' },
  ];

  it('builds the arguments', () => {
    expect(buildLintArgs('/w/a.http')).toEqual(['lint', '/w/a.http', '--json']);
    expect(buildLintArgs('/w/a.http', '/w')).toEqual(['lint', '/w/a.http', '--json', '--root', '/w']);
    expect(buildRunArgs({ file: 'a.http', root: '/w' })).toEqual(['run', 'a.http', '--root', '/w', '-o', 'json']);
  });

  it('parses the JSON array', () => {
    expect(parseLintOutput(JSON.stringify(issues))).toEqual(issues);
    expect(parseLintOutput('[]')).toEqual([]);
    expect(parseLintOutput('null')).toEqual([]);
  });

  it('returns null for anything that is not lint output', () => {
    expect(parseLintOutput('')).toBeNull();
    expect(parseLintOutput('Unknown command: lint')).toBeNull();
    expect(parseLintOutput('{"error":"x"}')).toBeNull();
  });

  it('maps 1-based positions to 0-based ranges', () => {
    expect(toDiagnostics(parseLintOutput(JSON.stringify(issues))!)).toEqual([
      { startLine: 2, startCharacter: 4, endLine: 2, endCharacter: 11, severity: 'error', message: 'unknown variable "x"' },
      { startLine: 6, startCharacter: 0, endLine: 7, endCharacter: 3, severity: 'warning', message: 'duplicate name' },
    ]);
  });

  it('covers the rest of the line when an issue has no end', () => {
    const parsed = parseLintOutput('[{"line":2,"column":3,"severity":"error","message":"m"},{"line":0,"column":0,"severity":"other","message":"n"}]')!;
    expect(parsed[1]).toMatchObject({ line: 1, column: 1, severity: 'error' });
    const lengths = [10, 20];
    expect(toDiagnostics(parsed, (line) => lengths[line])).toEqual([
      { startLine: 1, startCharacter: 2, endLine: 1, endCharacter: 20, severity: 'error', message: 'm' },
      { startLine: 0, startCharacter: 0, endLine: 0, endCharacter: 10, severity: 'error', message: 'n' },
    ]);
    // Without line lengths the range is still not empty.
    expect(toDiagnostics(parsed)[0].endCharacter).toBe(3);
  });

  it('keeps the rule id and drops issues of other files', () => {
    // What `rawrequest lint --json` prints today.
    const real = `[
  {
    "file": "api/failures.http",
    "line": 30,
    "column": 26,
    "endLine": 30,
    "endColumn": 39,
    "severity": "warning",
    "code": "unknown-variable",
    "message": "Nothing defines {{missingId}}"
  },
  { "file": "api/_env.http", "line": 1, "column": 1, "endLine": 1, "endColumn": 2, "severity": "error", "message": "elsewhere" },
  { "line": 2, "column": 1, "endLine": 2, "endColumn": 2, "severity": "error", "message": "no file named" }
]`;
    const parsed = parseLintOutput(real)!;
    const mine = issuesForFile(parsed, path.resolve('/w/api/failures.http'), path.resolve('/w'));
    expect(mine.map((i) => i.message)).toEqual(['Nothing defines {{missingId}}', 'no file named']);
    expect(toDiagnostics(mine)[0]).toEqual({
      startLine: 29, startCharacter: 25, endLine: 29, endCharacter: 38, severity: 'warning',
      message: 'Nothing defines {{missingId}}', code: 'unknown-variable',
    });
    expect(toDiagnostics(mine)[1]).not.toHaveProperty('code');
  });

  it('returns issues when the exit code is 1', async () => {
    const { exec, calls } = fake(ok(JSON.stringify(issues), 1));
    expect(await lintFile(exec, 'rawrequest', '/w/a.http')).toHaveLength(2);
    expect(calls[0].args).toEqual(['lint', '/w/a.http', '--json']);
  });

  it('degrades to null when the command is missing', async () => {
    expect(await lintFile(fake(ok('', 1, 'Unknown command: lint\n')).exec, 'rawrequest', 'a.http')).toBeNull();
    expect(await lintFile(fake(ok('usage...', 2)).exec, 'rawrequest', 'a.http')).toBeNull();
    expect(await lintFile(fake({ stdout: '', stderr: '', code: null, timedOut: true }).exec, 'rawrequest', 'a.http')).toBeNull();
  });

  it('asks help whether lint exists before ever calling it', async () => {
    const old = 'Usage:\n  rawrequest run <file> [options]\n  rawrequest envs <file>     List environments\n';
    const recent = `${old}  rawrequest lint <file>     Check a file\n`;
    expect(helpListsCommand(old, 'lint')).toBe(false);
    expect(helpListsCommand(recent, 'lint')).toBe(true);
    const { exec, calls } = fake(ok(recent));
    expect(await supportsLint(exec, 'rawrequest')).toBe(true);
    expect(calls[0].args).toEqual(['help']);
    expect(await supportsLint(fake(ok(old)).exec, 'rawrequest')).toBe(false);
    await expect(supportsLint(fake({ stdout: '', stderr: '', code: null, errorCode: 'ENOENT' }).exec, 'x')).rejects.toBeInstanceOf(BinaryNotFoundError);
  });
});

describe('small helpers', () => {
  it('reads environment names from `rawrequest envs`', () => {
    const out = 'Environments in a.http:\n\n  default:\n    baseUrl = http://x\n    note = a: b\n  pre-prod:\n    token = t\n';
    expect(parseEnvsOutput(out)).toEqual(['default', 'pre-prod']);
    expect(parseEnvsOutput('No environments found')).toEqual([]);
  });

  it('takes the error line from stderr', () => {
    expect(stderrMessage('warning: x\nError: file not found: a.http\n')).toBe('file not found: a.http');
    expect(stderrMessage('')).toBe('');
  });

  it('puts the temporary file beside the original with the same extension', () => {
    expect(tempPathFor(path.join('/w', 'api', 'users.rest'))).toBe(path.join('/w', 'api', '.users.rawrequest-unsaved.rest'));
  });
});
