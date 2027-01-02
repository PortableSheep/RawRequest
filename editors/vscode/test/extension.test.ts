import { chmodSync, existsSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import * as path from 'node:path';
import { afterAll, beforeEach, describe, expect, it, vi } from 'vitest';
import * as vscode from 'vscode';
import { activate, deactivate } from '../src/extension';
import { fake, makeDocument, Position, type FakeDocument } from './fake-vscode';

// Drives the real extension code against a stand-in editor API and a stand-in
// rawrequest binary, so the whole path from a CodeLens click to the response
// page is exercised without VS Code or the network.

const dir = mkdtempSync(path.join(tmpdir(), 'rawrequest-vscode-'));
const log = path.join(dir, 'calls.log');
const binary = path.join(dir, 'fake-rawrequest');

writeFileSync(
  binary,
  `#!/usr/bin/env node
const fs = require('fs');
const args = process.argv.slice(2);
fs.appendFileSync(process.env.FAKE_LOG, JSON.stringify({ args, cwd: process.cwd() }) + '\\n');
const mode = process.env.FAKE_MODE || 'ok';
if (args[0] === 'help') {
  console.log('Usage:\\n  rawrequest run <file>\\n  rawrequest envs <file>');
  if (mode !== 'old') console.log('  rawrequest lint <file>   Check a file');
} else if (args[0] === 'envs') {
  console.log('Environments in x:\\n\\n  from-cli:\\n    a = 1');
} else if (args[0] === 'lint') {
  console.log(JSON.stringify([
    { file: args[1], line: 2, column: 6, endLine: 2, endColumn: 12, severity: 'error', code: 'unknown-variable', message: 'unknown variable' },
    { file: '/somewhere/else.http', line: 1, column: 1, endLine: 1, endColumn: 2, severity: 'error', message: 'not this file' },
    { file: args[1], line: 1, column: 1, severity: 'warning', message: 'no end given' },
  ]));
  process.exit(1);
} else if (args[0] === 'run') {
  if (mode === 'broken') { console.error('Error: no requests found'); process.exit(1); }
  const content = fs.readFileSync(args[1], 'utf8');
  const result = (name, extra) => Object.assign({
    requestName: name, method: 'GET', url: 'https://x.test/' + name, status: 200, statusText: '200 OK',
    headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ args, content }), responseTime: 5,
    timing: { dnsLookup: 0, tcpConnect: 0, tlsHandshake: 0, timeToFirstByte: 4, contentTransfer: 1, total: 5 }, size: 10,
  }, extra);
  if (mode === 'chain') {
    console.log(JSON.stringify([result('first'), result('second', { assertions: [{ passed: false, message: '<b>nope</b>', stage: 'post' }] })]));
    process.exit(1);
  }
  console.log(JSON.stringify(result('only')));
}
`
);
chmodSync(binary, 0o755);

const TEXT = ['### one', 'GET {{baseUrl}}/one', '', '### a mock', '@mock', 'GET /mocked', '', '### three', '@name third', 'GET /three', ''].join('\n');

function calls(): Array<{ args: string[]; cwd: string }> {
  if (!existsSync(log)) return [];
  return readFileSync(log, 'utf8').trim().split('\n').filter(Boolean).map((l) => JSON.parse(l));
}

function open(name = 'api.http', text = TEXT, overrides: Partial<FakeDocument> = {}): FakeDocument {
  const file = path.join(dir, name);
  writeFileSync(file, text);
  const document = makeDocument(file, text, overrides);
  fake.documents.push(document);
  vscode.window.activeTextEditor = { document, selection: { active: new Position(0, 0) } } as never;
  return document;
}

function start(settings: Record<string, unknown> = {}) {
  fake.settings = { 'rawrequest.path': binary, 'rawrequest.lint.enabled': false, ...settings };
  const stored = new Map<string, unknown>();
  activate({
    subscriptions: [],
    workspaceState: { get: (k: string) => stored.get(k), update: async (k: string, v: unknown) => void stored.set(k, v) },
  } as never);
}

const run = (name: string, ...args: unknown[]) => fake.commands.get(name)!(...args) as Promise<void>;
const html = () => fake.panels[fake.panels.length - 1]?.webview.html ?? '';

describe.skipIf(process.platform === 'win32')('extension', () => {
  beforeEach(() => {
    deactivate();
    fake.reset();
    rmSync(log, { force: true });
    process.env.FAKE_LOG = log;
    process.env.FAKE_MODE = 'ok';
  });
  afterAll(() => rmSync(dir, { recursive: true, force: true }));

  it('offers Run all and a Run lens for every request that is not a mock', () => {
    start();
    const document = open();
    const lenses = fake.providers.codeLens.provideCodeLenses(document);
    expect(lenses.map((l: vscode.CodeLens) => [l.range.start.line, l.command!.command, l.command!.arguments?.[1]])).toEqual([
      [0, 'rawrequest.runAll', undefined],
      [1, 'rawrequest.runRequest', 1],
      [9, 'rawrequest.runRequest', 3],
    ]);
    expect(lenses[0].command.title).toContain('Run all (2)');
  });

  it('offers no lenses in a file with only mocks', () => {
    start();
    expect(fake.providers.codeLens.provideCodeLenses(open('mocks.http', '@mock\nGET /a\n'))).toEqual([]);
  });

  it('lists requests in the outline and folds them', () => {
    start();
    const document = open();
    const symbols = fake.providers.symbols.provideDocumentSymbols(document);
    expect(symbols.map((s: vscode.DocumentSymbol) => [s.name, s.detail, s.range.start.line, s.range.end.line])).toEqual([
      ['one', 'GET {{baseUrl}}/one', 0, 1],
      ['a mock', 'mock', 3, 5],
      ['third', 'GET /three', 7, 9],
    ]);
    expect(fake.providers.folding.provideFoldingRanges(document)).toEqual([
      { start: 0, end: 1 },
      { start: 3, end: 5 },
      { start: 7, end: 9 },
    ]);
  });

  it('runs the request of a lens by its position and shows the response', async () => {
    start({ 'rawrequest.defaultEnvironment': 'staging' });
    const document = open();
    await run('rawrequest.runRequest', document.uri, 3);
    expect(calls()).toEqual([
      { args: ['run', document.uri.fsPath, '--index', '3', '-e', 'staging', '-o', 'json'], cwd: expect.stringContaining(path.basename(dir)) },
    ]);
    expect(fake.panels).toHaveLength(1);
    expect(fake.panels[0].options).toMatchObject({ enableScripts: false });
    expect(html()).toContain('200 OK');
    expect(html()).toContain('api.http');
    expect(html()).toContain('environment staging');
    expect(html()).toContain('&quot;--index&quot;');
    expect(fake.messages).toEqual([]);
  });

  it('runs the request under the cursor', async () => {
    start();
    const document = open();
    vscode.window.activeTextEditor!.selection = { active: new Position(9, 3) } as never;
    await run('rawrequest.runRequest');
    expect(calls()[0].args).toEqual(['run', document.uri.fsPath, '--index', '3', '-o', 'json']);
  });

  it('does not run a mock', async () => {
    start();
    open();
    vscode.window.activeTextEditor!.selection = { active: new Position(5, 0) } as never;
    await run('rawrequest.runRequest');
    expect(calls()).toEqual([]);
    expect(fake.messages[0].text).toContain('mock definition');
  });

  it('runs the whole file without --index and reuses the response panel', async () => {
    start();
    const document = open();
    await run('rawrequest.runAll', document.uri);
    await run('rawrequest.runAll');
    expect(calls().map((c) => c.args)).toEqual([
      ['run', document.uri.fsPath, '-o', 'json'],
      ['run', document.uri.fsPath, '-o', 'json'],
    ]);
    expect(fake.panels).toHaveLength(1);
    expect(fake.panels[0].reveals).toBe(1);
  });

  it('shows every step of a chain even though the exit code is 1', async () => {
    process.env.FAKE_MODE = 'chain';
    start();
    await run('rawrequest.runRequest', open().uri, 1);
    expect(html()).toContain('Step 1 of 2');
    expect(html()).toContain('Step 2 of 2');
    expect(html()).toContain('&lt;b&gt;nope&lt;/b&gt;');
    expect(html()).not.toContain('<b>nope</b>');
  });

  it('shows the CLI error when the run produces no JSON', async () => {
    process.env.FAKE_MODE = 'broken';
    start();
    await run('rawrequest.runRequest', open().uri, 1);
    expect(html()).toContain('RawRequest: no requests found.');
  });

  it('explains how to install when the binary is missing', async () => {
    start({ 'rawrequest.path': path.join(dir, 'not-installed') });
    await run('rawrequest.runRequest', open().uri, 1);
    expect(fake.panels).toHaveLength(0);
    expect(fake.messages).toHaveLength(1);
    expect(fake.messages[0]).toMatchObject({ level: 'error' });
    expect(fake.messages[0].text).toContain('rawrequest.path');
    expect(fake.messages[0].text).toContain('Install RawRequest');
  });

  it('saves a modified file before running it', async () => {
    start();
    const save = vi.fn(async () => true);
    const document = open('dirty.http', TEXT, { isDirty: true, save });
    await run('rawrequest.runRequest', document.uri, 1);
    expect(save).toHaveBeenCalledOnce();
    expect(calls()[0].args[1]).toBe(document.uri.fsPath);
  });

  it('runs unsaved text from a temporary file beside the original when saving is off', async () => {
    start({ 'rawrequest.saveBeforeRun': false });
    const save = vi.fn(async () => true);
    const unsaved = `${TEXT}\n### new\nGET /unsaved-edit\n`;
    const document = open('draft.http', TEXT, { isDirty: true, save, getText: () => unsaved });
    await run('rawrequest.runRequest', document.uri, 4);
    const temp = path.join(dir, '.draft.rawrequest-unsaved.http');
    expect(save).not.toHaveBeenCalled();
    expect(calls()[0].args).toEqual(['run', temp, '--index', '4', '-o', 'json']);
    expect(html()).toContain('GET /unsaved-edit'); // the binary read the unsaved text
    expect(existsSync(temp)).toBe(false); // and the file is gone again
    expect(readFileSync(document.uri.fsPath, 'utf8')).toBe(TEXT);
    expect(readdirSync(dir).filter((f) => f.includes('unsaved'))).toEqual([]);
  });

  it('refuses to run a document that is not on disk', async () => {
    start();
    const document = open();
    (document as { uri: unknown }).uri = vscode.Uri.parse('untitled:Untitled-1');
    await run('rawrequest.runAll');
    expect(calls()).toEqual([]);
    expect(fake.messages[0]).toMatchObject({ level: 'warning' });
  });

  it('offers environments from the file, environment files and the binary, and uses the pick', async () => {
    start();
    fake.workspaceFolder = dir;
    writeFileSync(path.join(dir, 'http-client.env.json'), '{"$shared":{},"from-json":{}}');
    const document = open('envs.http', `@env.dev.baseUrl http://x\n${TEXT}`);
    fake.quickPick = (items) => items.find((i) => i.label === 'from-json');
    await run('rawrequest.selectEnvironment');
    expect(fake.quickPickItems.map((i) => i.label).slice(1)).toEqual(['dev', 'from-json', 'from-cli']);
    const status = fake.statusItems.find((s) => s.command === 'rawrequest.selectEnvironment')!;
    expect(status.text).toContain('from-json');
    expect(status.visible).toBe(true);

    rmSync(log, { force: true });
    await run('rawrequest.runRequest', document.uri, 1);
    expect(calls()[0].args).toEqual(['run', document.uri.fsPath, '--index', '1', '-e', 'from-json', '--root', dir, '-o', 'json']);

    fake.quickPick = (items) => items[0]; // "No environment"
    await run('rawrequest.selectEnvironment');
    expect(status.text).toContain('default');
    rmSync(path.join(dir, 'http-client.env.json'));
  });

  it('publishes lint results as diagnostics when a file is opened or saved', async () => {
    start({ 'rawrequest.lint.enabled': true });
    const document = open();
    fake.onOpen.fire(document);
    await vi.waitFor(() => expect(fake.diagnostics.get(document.uri.fsPath)).toHaveLength(2));
    const [first, second] = fake.diagnostics.get(document.uri.fsPath)!;
    expect(first).toMatchObject({
      message: 'unknown variable',
      severity: vscode.DiagnosticSeverity.Error,
      source: 'rawrequest',
      code: 'unknown-variable',
      range: { start: { line: 1, character: 5 }, end: { line: 1, character: 11 } },
    });
    expect(second).toMatchObject({
      severity: vscode.DiagnosticSeverity.Warning,
      range: { start: { line: 0, character: 0 }, end: { line: 0, character: '### one'.length } },
    });
    expect(calls().map((c) => c.args[0])).toEqual(['help', 'lint']);

    fake.onSave.fire(document);
    await vi.waitFor(() => expect(calls().map((c) => c.args[0])).toEqual(['help', 'lint', 'lint']));
    fake.onClose.fire(document);
    expect(fake.diagnostics.has(document.uri.fsPath)).toBe(false);
  });

  it('never calls lint on a binary that does not have it, and says nothing', async () => {
    process.env.FAKE_MODE = 'old';
    start({ 'rawrequest.lint.enabled': true });
    const document = open();
    fake.onOpen.fire(document);
    fake.onSave.fire(document);
    await vi.waitFor(() => expect(calls().length).toBeGreaterThan(0));
    await new Promise((resolve) => setTimeout(resolve, 300));
    expect(calls().map((c) => c.args[0])).toEqual(['help']);
    expect(fake.diagnostics.size).toBe(0);
    expect(fake.messages).toEqual([]);
  });

  it('stays quiet when linting cannot find the binary', async () => {
    start({ 'rawrequest.lint.enabled': true, 'rawrequest.path': path.join(dir, 'not-installed') });
    fake.onOpen.fire(open());
    await vi.waitFor(() => expect(fake.outputLines.some((l) => l.startsWith('lint:'))).toBe(true));
    expect(fake.messages).toEqual([]);
    expect(fake.diagnostics.size).toBe(0);
  });

  it('ignores files of other languages', async () => {
    start({ 'rawrequest.lint.enabled': true });
    fake.onOpen.fire(open('notes.md', '# hi', { languageId: 'markdown' }));
    await new Promise((resolve) => setTimeout(resolve, 150));
    expect(calls()).toEqual([]);
  });
});
