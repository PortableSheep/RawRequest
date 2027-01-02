// A small stand-in for the "vscode" module, enough to activate the extension
// and drive its commands and providers from tests.

type Listener<T> = (value: T) => unknown;

function event<T>() {
  const listeners: Listener<T>[] = [];
  const subscribe = (listener: Listener<T>) => {
    listeners.push(listener);
    return { dispose() {} };
  };
  return { subscribe, fire: (value: T) => listeners.forEach((l) => l(value)), clear: () => void (listeners.length = 0) };
}

export class Uri {
  private constructor(readonly scheme: string, readonly fsPath: string) {}
  static file(path: string) {
    return new Uri('file', path);
  }
  static parse(value: string) {
    const [scheme, ...rest] = value.split(':');
    return new Uri(scheme, rest.join(':'));
  }
  toString() {
    return `${this.scheme}:${this.fsPath}`;
  }
}

export class Position {
  constructor(readonly line: number, readonly character: number) {}
}

export class Range {
  readonly start: Position;
  readonly end: Position;
  constructor(startLine: number, startCharacter: number, endLine: number, endCharacter: number) {
    this.start = new Position(startLine, startCharacter);
    this.end = new Position(endLine, endCharacter);
  }
}

export class CodeLens {
  constructor(readonly range: Range, readonly command?: { title: string; command: string; arguments?: unknown[] }) {}
}

export class DocumentSymbol {
  constructor(
    readonly name: string,
    readonly detail: string,
    readonly kind: number,
    readonly range: Range,
    readonly selectionRange: Range
  ) {}
}

export class FoldingRange {
  constructor(readonly start: number, readonly end: number) {}
}

export class Diagnostic {
  source?: string;
  code?: string;
  constructor(readonly range: Range, readonly message: string, readonly severity: number) {}
}

export const DiagnosticSeverity = { Error: 0, Warning: 1, Information: 2, Hint: 3 };
export const SymbolKind = { Function: 11, Interface: 10 };
export const StatusBarAlignment = { Left: 1, Right: 2 };
export const ViewColumn = { Beside: -2 };

export class EventEmitter<T> {
  private readonly inner = event<T>();
  readonly event = this.inner.subscribe;
  fire(value: T) {
    this.inner.fire(value);
  }
  dispose() {}
}

export interface FakeDocument {
  uri: Uri;
  languageId: string;
  version: number;
  isDirty: boolean;
  isClosed: boolean;
  lineCount: number;
  getText(): string;
  lineAt(line: number): { text: string; range: Range };
  validateRange(range: Range): Range;
  save(): Promise<boolean>;
}

export function makeDocument(path: string, text: string, overrides: Partial<FakeDocument> = {}): FakeDocument {
  const lines = text.split(/\r?\n/);
  return {
    uri: Uri.file(path),
    languageId: 'rawrequest-http',
    version: 1,
    isDirty: false,
    isClosed: false,
    lineCount: lines.length,
    getText: () => text,
    lineAt: (line) => ({ text: lines[line], range: new Range(line, 0, line, lines[line].length) }),
    validateRange: (range) => range,
    save: async () => true,
    ...overrides,
  };
}

interface Panel {
  title: string;
  options: Record<string, unknown>;
  webview: { html: string };
  reveals: number;
  onDidDispose(listener: () => void): void;
  reveal(): void;
}

export const fake = {
  settings: {} as Record<string, unknown>,
  commands: new Map<string, (...args: unknown[]) => unknown>(),
  providers: {} as Record<string, any>,
  diagnostics: new Map<string, Diagnostic[]>(),
  panels: [] as Panel[],
  messages: [] as Array<{ level: 'info' | 'warning' | 'error'; text: string }>,
  statusItems: [] as Array<{ text: string; visible: boolean; command?: string }>,
  outputLines: [] as string[],
  documents: [] as FakeDocument[],
  workspaceFolder: undefined as string | undefined,
  quickPick: undefined as ((items: Array<{ label: string }>) => { label: string } | undefined) | undefined,
  quickPickItems: [] as Array<{ label: string }>,
  onOpen: event<FakeDocument>(),
  onSave: event<FakeDocument>(),
  onClose: event<FakeDocument>(),
  onActiveEditor: event<unknown>(),
  onConfig: event<{ affectsConfiguration(section: string): boolean }>(),
  reset() {
    this.settings = {};
    this.commands.clear();
    this.providers = {};
    this.diagnostics.clear();
    this.panels = [];
    this.messages = [];
    this.statusItems = [];
    this.outputLines = [];
    this.documents = [];
    this.workspaceFolder = undefined;
    this.quickPick = undefined;
    this.quickPickItems = [];
    for (const e of [this.onOpen, this.onSave, this.onClose, this.onActiveEditor, this.onConfig]) e.clear();
    window.activeTextEditor = undefined;
  },
};

const message = (level: 'info' | 'warning' | 'error') => async (text: string) => {
  fake.messages.push({ level, text });
  return undefined;
};

export const window = {
  activeTextEditor: undefined as { document: FakeDocument; selection: { active: Position } } | undefined,
  createOutputChannel: () => ({ appendLine: (line: string) => void fake.outputLines.push(line), dispose() {} }),
  createStatusBarItem: () => {
    const item = {
      text: '',
      tooltip: '',
      command: undefined as string | undefined,
      visible: false,
      show() {
        item.visible = true;
      },
      hide() {
        item.visible = false;
      },
      dispose() {},
    };
    fake.statusItems.push(item);
    return item;
  },
  createWebviewPanel: (_type: string, title: string, _show: unknown, options: Record<string, unknown>) => {
    const panel: Panel = {
      title,
      options,
      webview: { html: '' },
      reveals: 0,
      onDidDispose() {},
      reveal() {
        panel.reveals++;
      },
    };
    fake.panels.push(panel);
    return panel;
  },
  showInformationMessage: message('info'),
  showWarningMessage: message('warning'),
  showErrorMessage: message('error'),
  showQuickPick: async (items: Array<{ label: string }>) => {
    fake.quickPickItems = items;
    return fake.quickPick?.(items);
  },
  onDidChangeActiveTextEditor: fake.onActiveEditor.subscribe,
};

export const workspace = {
  get textDocuments() {
    return fake.documents;
  },
  getConfiguration: (section: string) => ({
    get: (key: string, fallback?: unknown) => fake.settings[`${section}.${key}`] ?? fallback,
  }),
  getWorkspaceFolder: () => (fake.workspaceFolder ? { uri: Uri.file(fake.workspaceFolder) } : undefined),
  openTextDocument: async (uri: Uri) => {
    const found = fake.documents.find((d) => d.uri.fsPath === uri.fsPath);
    if (!found) throw new Error(`no such document: ${uri.fsPath}`);
    return found;
  },
  onDidOpenTextDocument: fake.onOpen.subscribe,
  onDidSaveTextDocument: fake.onSave.subscribe,
  onDidCloseTextDocument: fake.onClose.subscribe,
  onDidChangeConfiguration: fake.onConfig.subscribe,
};

const register = (kind: string) => (_selector: unknown, provider: unknown) => {
  fake.providers[kind] = provider;
  return { dispose() {} };
};

export const languages = {
  registerCodeLensProvider: register('codeLens'),
  registerDocumentSymbolProvider: register('symbols'),
  registerFoldingRangeProvider: register('folding'),
  createDiagnosticCollection: () => ({
    set: (uri: Uri, list: Diagnostic[]) => void fake.diagnostics.set(uri.fsPath, list),
    delete: (uri: Uri) => void fake.diagnostics.delete(uri.fsPath),
    dispose() {},
  }),
};

export const commands = {
  registerCommand: (name: string, handler: (...args: unknown[]) => unknown) => {
    fake.commands.set(name, handler);
    return { dispose() {} };
  },
  executeCommand: async (name: string, ...args: unknown[]) => fake.commands.get(name)?.(...args),
};

export const env = { openExternal: async () => true };
