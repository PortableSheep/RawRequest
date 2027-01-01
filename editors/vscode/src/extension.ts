import * as fs from 'node:fs/promises';
import * as path from 'node:path';
import * as vscode from 'vscode';
import {
  BinaryNotFoundError,
  CliError,
  issuesForFile,
  lintFile,
  nodeExec,
  parseEnvsOutput,
  runRequests,
  supportsLint,
  tempPathFor,
  toDiagnostics,
  type RunResult,
} from './cli';
import { discoverEnvironments } from './environments';
import { locateRequests, requestAtLine, requestLabel, type LocatedRequest } from './locator';
import { renderResponseHtml, summarize } from './render';

const LANGUAGE = 'rawrequest-http';
const ENV_KEY = 'rawrequest.environment';

let output: vscode.OutputChannel;
let state: vscode.Memento;
let statusItem: vscode.StatusBarItem;
let runItem: vscode.StatusBarItem;
let diagnostics: vscode.DiagnosticCollection;
let panel: vscode.WebviewPanel | undefined;
let running: AbortController | undefined;
const lintSupport = new Map<string, Promise<boolean>>();

const isHttp = (document: vscode.TextDocument | undefined): document is vscode.TextDocument =>
  !!document && document.languageId === LANGUAGE;

const config = (scope?: vscode.Uri) => vscode.workspace.getConfiguration('rawrequest', scope);
const binaryPath = (scope?: vscode.Uri) => config(scope).get<string>('path')?.trim() || 'rawrequest';

function environment(scope?: vscode.Uri): string {
  const picked = state.get<string>(ENV_KEY);
  return picked !== undefined ? picked : (config(scope).get<string>('defaultEnvironment')?.trim() ?? '');
}

function workspaceRoot(uri: vscode.Uri): string | undefined {
  return vscode.workspace.getWorkspaceFolder(uri)?.uri.fsPath;
}

export function activate(context: vscode.ExtensionContext): void {
  state = context.workspaceState;
  output = vscode.window.createOutputChannel('RawRequest');
  diagnostics = vscode.languages.createDiagnosticCollection('rawrequest');
  statusItem = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Right, 100);
  statusItem.command = 'rawrequest.selectEnvironment';
  runItem = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Left, 0);
  runItem.text = '$(loading~spin) RawRequest: running (click to cancel)';
  runItem.command = 'rawrequest.cancelRun';

  const selector: vscode.DocumentSelector = { language: LANGUAGE };
  context.subscriptions.push(
    output,
    diagnostics,
    statusItem,
    runItem,
    vscode.languages.registerCodeLensProvider(selector, { provideCodeLenses }),
    vscode.languages.registerDocumentSymbolProvider(selector, { provideDocumentSymbols }),
    vscode.languages.registerFoldingRangeProvider(selector, { provideFoldingRanges }),
    vscode.commands.registerCommand('rawrequest.runRequest', runRequestCommand),
    vscode.commands.registerCommand('rawrequest.runAll', runAllCommand),
    vscode.commands.registerCommand('rawrequest.selectEnvironment', selectEnvironment),
    vscode.commands.registerCommand('rawrequest.cancelRun', () => running?.abort()),
    vscode.commands.registerCommand('rawrequest.lint', () => {
      const document = vscode.window.activeTextEditor?.document;
      if (isHttp(document)) return lint(document, true);
    }),
    vscode.window.onDidChangeActiveTextEditor(updateStatus),
    vscode.workspace.onDidOpenTextDocument((document) => void lint(document)),
    vscode.workspace.onDidSaveTextDocument((document) => void lint(document)),
    vscode.workspace.onDidCloseTextDocument((document) => diagnostics.delete(document.uri)),
    vscode.workspace.onDidChangeConfiguration((event) => {
      if (!event.affectsConfiguration('rawrequest')) return;
      lintSupport.clear();
      updateStatus();
      for (const document of vscode.workspace.textDocuments) void lint(document);
    })
  );

  updateStatus();
  for (const document of vscode.workspace.textDocuments) void lint(document);
}

export function deactivate(): void {
  running?.abort();
  running = undefined;
  panel = undefined;
  lintSupport.clear();
}

// ---- editor features -------------------------------------------------------

function provideCodeLenses(document: vscode.TextDocument): vscode.CodeLens[] {
  const runnable = locateRequests(document.getText()).filter((request) => !request.isMock);
  if (!runnable.length) return [];
  const lenses = [
    new vscode.CodeLens(new vscode.Range(0, 0, 0, 0), {
      title: `$(run-all) Run all (${runnable.length})`,
      command: 'rawrequest.runAll',
      arguments: [document.uri],
    }),
  ];
  for (const request of runnable) {
    const range = new vscode.Range(request.requestLine, 0, request.requestLine, 0);
    lenses.push(
      new vscode.CodeLens(range, {
        title: '$(play) Run',
        tooltip: `Run ${requestLabel(request)}`,
        command: 'rawrequest.runRequest',
        arguments: [document.uri, request.index],
      })
    );
  }
  return lenses;
}

function blockRange(document: vscode.TextDocument, request: LocatedRequest): vscode.Range {
  const last = Math.min(Math.max(request.endLine - 1, request.requestLine), document.lineCount - 1);
  return new vscode.Range(request.startLine, 0, last, document.lineAt(last).text.length);
}

function provideDocumentSymbols(document: vscode.TextDocument): vscode.DocumentSymbol[] {
  return locateRequests(document.getText()).map((request) => {
    const line = document.lineAt(request.requestLine);
    return new vscode.DocumentSymbol(
      requestLabel(request) || request.method,
      request.isMock ? 'mock' : `${request.method} ${request.url}`,
      request.isMock ? vscode.SymbolKind.Interface : vscode.SymbolKind.Function,
      blockRange(document, request),
      line.range
    );
  });
}

function provideFoldingRanges(document: vscode.TextDocument): vscode.FoldingRange[] {
  return locateRequests(document.getText())
    .filter((request) => request.endLine - 1 > request.startLine)
    .map((request) => new vscode.FoldingRange(request.startLine, request.endLine - 1));
}

function updateStatus(): void {
  const document = vscode.window.activeTextEditor?.document;
  if (!isHttp(document)) {
    statusItem.hide();
    return;
  }
  const env = environment(document.uri);
  statusItem.text = `$(server-environment) ${env || 'default'}`;
  statusItem.tooltip = 'RawRequest environment (click to change)';
  statusItem.show();
}

async function selectEnvironment(): Promise<void> {
  const document = vscode.window.activeTextEditor?.document;
  const names: string[] = [];
  if (isHttp(document)) {
    const onDisk = document.uri.scheme === 'file';
    const file = onDisk ? document.uri.fsPath : undefined;
    names.push(...discoverEnvironments(document.getText(), file, file && workspaceRoot(document.uri)));
    if (file && !document.isDirty) {
      // The binary knows about environment files this extension may not.
      try {
        const result = await nodeExec(binaryPath(document.uri), ['envs', file], { timeoutMs: 5000 });
        if (result.code === 0) {
          for (const name of parseEnvsOutput(result.stdout)) if (!names.includes(name)) names.push(name);
        }
      } catch {
        // the scan above is enough
      }
    }
  }
  const current = environment(document?.uri);
  if (current && !names.includes(current)) names.push(current);

  const fallback: vscode.QuickPickItem = { label: '$(circle-slash) No environment', description: "use the CLI's default" };
  const items: vscode.QuickPickItem[] = [
    fallback,
    ...names.map((name) => ({ label: name, description: name === current ? 'current' : undefined })),
  ];
  const picked = await vscode.window.showQuickPick(items, { placeHolder: 'Environment for RawRequest runs' });
  if (!picked) return;
  await state.update(ENV_KEY, picked === fallback ? '' : picked.label);
  updateStatus();
}

// ---- running ---------------------------------------------------------------

async function documentFor(uri?: vscode.Uri): Promise<vscode.TextDocument | undefined> {
  if (uri instanceof vscode.Uri) return vscode.workspace.openTextDocument(uri);
  const document = vscode.window.activeTextEditor?.document;
  if (isHttp(document)) return document;
  void vscode.window.showInformationMessage('RawRequest: open a .http or .rest file first.');
  return undefined;
}

async function runRequestCommand(uri?: vscode.Uri, index?: number): Promise<void> {
  const document = await documentFor(uri);
  if (!document) return;
  const requests = locateRequests(document.getText());
  let request: LocatedRequest | undefined;
  if (typeof index === 'number') {
    request = requests.find((r) => r.index === index);
  } else {
    const editor = vscode.window.activeTextEditor;
    const line = editor?.document === document ? editor.selection.active.line : 0;
    request = requestAtLine(requests, line);
  }
  if (!request) {
    void vscode.window.showInformationMessage('RawRequest: there is no request here to run.');
    return;
  }
  if (request.isMock) {
    void vscode.window.showInformationMessage(
      'RawRequest: this is a mock definition, not a request. Start mocks with `rawrequest mock <file>`.'
    );
    return;
  }
  await run(document, request);
}

async function runAllCommand(uri?: vscode.Uri): Promise<void> {
  const document = await documentFor(uri);
  if (document) await run(document);
}

/** Returns the path to run and a cleanup step, or undefined when there is nothing on disk to run. */
async function fileToRun(
  document: vscode.TextDocument
): Promise<{ file: string; cleanup: () => Promise<void> } | undefined> {
  const none = async () => {};
  if (document.uri.scheme !== 'file') {
    void vscode.window.showWarningMessage('RawRequest: save this file to disk before running it.');
    return undefined;
  }
  const file = document.uri.fsPath;
  if (!document.isDirty) return { file, cleanup: none };
  if (config(document.uri).get<boolean>('saveBeforeRun', true)) {
    if (await document.save()) return { file, cleanup: none };
    void vscode.window.showWarningMessage('RawRequest: the file could not be saved, so it was not run.');
    return undefined;
  }
  const temp = tempPathFor(file);
  await fs.writeFile(temp, document.getText(), 'utf8');
  return { file: temp, cleanup: () => fs.rm(temp, { force: true }) };
}

async function run(document: vscode.TextDocument, request?: LocatedRequest): Promise<void> {
  if (running) {
    void vscode.window.showInformationMessage('RawRequest: a run is already in progress.');
    return;
  }
  const target = await fileToRun(document);
  if (!target) return;

  const binary = binaryPath(document.uri);
  const env = environment(document.uri);
  const name = path.basename(document.uri.fsPath);
  const controller = new AbortController();
  running = controller;
  runItem.show();
  try {
    const results = await runRequests(
      nodeExec,
      binary,
      { file: target.file, index: request?.index, environment: env, root: workspaceRoot(document.uri) },
      {
        cwd: path.dirname(target.file),
        timeoutMs: Math.max(1, config(document.uri).get<number>('timeoutSeconds', 300)) * 1000,
        signal: controller.signal,
      }
    );
    showResponse(results, { file: name, environment: env });
    output.appendLine(`${name}${request ? ` #${request.index}` : ''}: ${summarize(results)}`);
  } catch (error) {
    if (controller.signal.aborted) return;
    const message = error instanceof Error ? error.message : String(error);
    const stderr = error instanceof CliError ? (error.result?.stderr ?? '') : '';
    output.appendLine(message);
    if (stderr.trim()) output.appendLine(stderr.trim());
    if (error instanceof BinaryNotFoundError) {
      const choice = await vscode.window.showErrorMessage(message, 'Open Settings', 'Install Instructions');
      if (choice === 'Open Settings') {
        await vscode.commands.executeCommand('workbench.action.openSettings', 'rawrequest.path');
      } else if (choice === 'Install Instructions') {
        await vscode.env.openExternal(vscode.Uri.parse('https://github.com/portablesheep/RawRequest#quick-install'));
      }
    } else {
      showResponse([], { file: name, environment: env, error: message, detail: stderr });
    }
  } finally {
    running = undefined;
    runItem.hide();
    await target.cleanup().catch(() => undefined);
  }
}

function showResponse(results: RunResult[], context: Parameters<typeof renderResponseHtml>[1]): void {
  if (!panel) {
    panel = vscode.window.createWebviewPanel(
      'rawrequest.response',
      'RawRequest Response',
      { viewColumn: vscode.ViewColumn.Beside, preserveFocus: true },
      { enableScripts: false, enableCommandUris: false, localResourceRoots: [] }
    );
    panel.onDidDispose(() => (panel = undefined));
  } else {
    panel.reveal(undefined, true);
  }
  panel.webview.html = renderResponseHtml(results, context);
}

// ---- lint ------------------------------------------------------------------

async function lint(document: vscode.TextDocument, explicit = false): Promise<void> {
  if (!isHttp(document) || document.uri.scheme !== 'file') return;
  if (!explicit && !config(document.uri).get<boolean>('lint.enabled', true)) {
    diagnostics.delete(document.uri);
    return;
  }
  const binary = binaryPath(document.uri);
  if (explicit) lintSupport.delete(binary); // the binary may have been updated since it was last asked
  try {
    let supported = lintSupport.get(binary);
    if (!supported) {
      supported = supportsLint(nodeExec, binary);
      lintSupport.set(binary, supported);
      supported.catch(() => lintSupport.delete(binary));
    }
    if (!(await supported)) {
      if (explicit) void vscode.window.showInformationMessage('RawRequest: this rawrequest binary has no lint command. Update it to lint files.');
      return;
    }
    const version = document.version;
    const cwd = path.dirname(document.uri.fsPath);
    const all = await lintFile(nodeExec, binary, document.uri.fsPath, { cwd, timeoutMs: 30_000 }, workspaceRoot(document.uri));
    if (all === null || document.isClosed || document.version !== version) return;
    const issues = issuesForFile(all, document.uri.fsPath, cwd);
    const lineLength = (line: number) => (line < document.lineCount ? document.lineAt(line).text.length : 0);
    diagnostics.set(
      document.uri,
      toDiagnostics(issues, lineLength).map((d) => {
        const diagnostic = new vscode.Diagnostic(
          document.validateRange(new vscode.Range(d.startLine, d.startCharacter, d.endLine, d.endCharacter)),
          d.message,
          d.severity === 'warning' ? vscode.DiagnosticSeverity.Warning : vscode.DiagnosticSeverity.Error
        );
        diagnostic.source = 'rawrequest';
        if (d.code) diagnostic.code = d.code;
        return diagnostic;
      })
    );
  } catch (error) {
    // Linting runs in the background: a missing or old binary is not worth a popup.
    output.appendLine(`lint: ${error instanceof Error ? error.message : String(error)}`);
    if (explicit && error instanceof BinaryNotFoundError) void vscode.window.showErrorMessage(error.message);
  }
}
