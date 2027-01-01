import { scriptLines } from './scriptBlock';

// Finds the requests in a .http file the way the RawRequest binary does. The
// rules mirror internal/cli/parser.go and the desktop app's parse-http-file.ts;
// both are held to testdata/http-corpus, and so is this file's test.

export const METHODS = 'GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS|TRACE|CONNECT|GRAPHQL|WEBSOCKET|WS|GRPC';

export interface LocatedRequest {
  /** 1-based position among all requests in the file, as `rawrequest list` counts them. */
  index: number;
  /** 0-based line where the block begins: its `###`, first directive or script. */
  startLine: number;
  /** 0-based line of the request line (for `@mockinit`, that directive). */
  requestLine: number;
  /** 0-based line after the last one that belongs to the request. */
  endLine: number;
  /** From `@name`, `# @name` or `### name:`. */
  name?: string;
  /** From `### title`. */
  title?: string;
  method: string;
  url: string;
  isMock: boolean;
  /** From `@depends`. */
  depends?: string;
}

const METHOD = new RegExp(`^(${METHODS})\\s+(.+)$`, 'i');
const BODY_METHOD = new RegExp(
  `^(${METHODS})\\s+(https?://|wss?://|grpcs?://|/|\\{\\{|localhost\\b)\\S*(\\s+HTTP/\\S+)?$`
);
const HTTP_VERSION = /\s+HTTP\/\d(\.\d)?$/;
export const ENV_VAR = /^@env\.([\w-]+)\.([\w.-]+)\s*(?:=|\s+)\s*(.+)$/;
const ASSIGNMENT = /^@[\w.-]+\s*=/;
const HEADER = /^([A-Za-z0-9!#$%&'*+.^_`|~-]+)\s*:\s*(.*)$/;
const DIRECTIVE =
  /^@(name|depends|group|load|timeout|no-history|no-redirect|no-cookies|no-cookie-jar|insecure|proxy|ca|cert|proto|auth|mock|mockinit|retry|delay|if|skip|expect|save|openapi)(\s|$)/;
const COMMENTED_DIRECTIVE = /^(?:#|\/\/)\s*@(name\s+\S|no-redirect\s*$|no-cookie-jar\s*$)/;
const LOAD_PAIR = /[A-Za-z_][\w-]*\s*[=:]\s*("[^"]*"|'[^']*'|[^\s,]+)/;

const isComment = (line: string) => line.startsWith('#') || line.startsWith('//');
const isSeparator = (line: string) => line.trim().startsWith('###');

export function splitLines(text: string): string[] {
  return text.replace(/\r\n/g, '\n').split('\n');
}

/** Every request in the file, mocks included, in file order. */
export function locateRequests(text: string | string[]): LocatedRequest[] {
  return new Locator(typeof text === 'string' ? splitLines(text) : text).run();
}

/**
 * The request the cursor is in: the one whose block holds the line, else the
 * closest one above it, else the first.
 */
export function requestAtLine(requests: LocatedRequest[], line: number): LocatedRequest | undefined {
  let found: LocatedRequest | undefined;
  for (const request of requests) {
    if (request.startLine > line) break;
    found = request;
  }
  return found ?? requests[0];
}

/** What to show for a request: its name, else its title, else "METHOD url". */
export function requestLabel(request: LocatedRequest): string {
  return request.name || request.title || `${request.method} ${request.url}`;
}

interface Pending {
  name?: string;
  title?: string;
  depends?: string;
  isMock?: boolean;
  /** First line that contributed to the pending request. */
  startLine?: number;
}

interface Current {
  located: LocatedRequest;
  isForm: boolean;
}

class Locator {
  private readonly out: LocatedRequest[] = [];
  private pending: Pending = {};
  private current: Current | null = null;
  private inBody = false;
  private hasBody = false;
  private firstBodyLine = '';
  private at = 0;

  constructor(private readonly lines: string[]) {}

  run(): LocatedRequest[] {
    while (this.at < this.lines.length) {
      this.at += this.step(this.at);
    }
    this.at = this.lines.length;
    this.finalize();
    return this.out;
  }

  private touch(i: number): void {
    this.pending.startLine ??= i;
  }

  private step(i: number): number {
    const raw = this.lines[i];
    const line = raw.trim();

    if (isSeparator(line)) {
      this.finalize();
      this.pending.startLine = i;
      this.separator(line);
      return 1;
    }
    const script = scriptLines(this.lines, i);
    if (script) {
      if (!this.current) this.touch(i);
      return script;
    }
    if (this.current && this.inBody) {
      return this.bodyLine(i, line);
    }
    if (!line) {
      this.inBody = !!this.current;
      return 1;
    }
    if (isComment(line)) {
      return COMMENTED_DIRECTIVE.test(line) ? this.directive(i, line.replace(/^[#/]+/, '').trim()) : 1;
    }
    if (line[0] === '@') {
      return this.directive(i, line);
    }
    const method = line.match(METHOD);
    if (method) {
      // One request line per block; a second one directly below is ignored.
      if (!this.current) return this.start(i, method[1].toUpperCase(), method[2]);
      if (this.current.located.method !== 'MOCKINIT') return 1;
    }
    if (!this.current) return 1;

    const header = line.match(HEADER);
    if (header) {
      if (header[1].toLowerCase() === 'content-type' && header[2].toLowerCase().includes('x-www-form-urlencoded')) {
        this.current.isForm = true;
      }
      return 1;
    }
    this.inBody = true;
    return this.bodyLine(i, line);
  }

  private start(i: number, method: string, target: string): number {
    const pending = this.pending;
    this.pending = {};
    const located: LocatedRequest = {
      index: 0,
      startLine: pending.startLine ?? this.at,
      requestLine: this.at,
      endLine: this.at + 1,
      method,
      url: target.replace(HTTP_VERSION, ''),
      isMock: !!pending.isMock,
    };
    if (pending.name) located.name = pending.name;
    if (pending.title) located.title = pending.title;
    if (pending.depends) located.depends = pending.depends;
    this.current = { located, isForm: false };
    this.resetBody();

    // Indented lines starting with ? or & continue a long query string.
    let n = 1;
    for (; i + n < this.lines.length && /^[ \t]\s*[?&]/.test(this.lines[i + n]); n++) {
      located.url += this.lines[i + n].trim().replace(HTTP_VERSION, '');
    }
    return n;
  }

  private bodyLine(i: number, line: string): number {
    const method = this.current!.located.method;
    const empty = !this.hasBody;
    const structured = this.structuredBody() || (empty && /^(GET|HEAD|OPTIONS)$/.test(method));

    if ((structured && BODY_METHOD.test(line)) || this.startsNextRequest(i)) {
      this.finalize();
      return this.step(i);
    }
    if (structured && isComment(line)) return 1;
    if (
      (structured || empty) &&
      method !== 'GRAPHQL' &&
      (DIRECTIVE.test(line) || ASSIGNMENT.test(line) || ENV_VAR.test(line))
    ) {
      return this.directive(i, line);
    }
    this.hasBody ||= !!line;
    if (!this.firstBodyLine && !isComment(line)) this.firstBodyLine = line;
    return 1;
  }

  /** Whether the body so far is JSON or form data. */
  private structuredBody(): boolean {
    const { located, isForm } = this.current!;
    if (located.method === 'GRAPHQL' || located.method === 'MOCKINIT') return false;
    if (isForm) return true;
    const first = this.firstBodyLine;
    return !!first && (first[0] === '[' || (first[0] === '{' && !first.startsWith('{{')));
  }

  /**
   * Recognises a directive block leading to another request line, so files
   * that omit the ### separator still split correctly.
   */
  private startsNextRequest(i: number): boolean {
    const line = this.lines[i].trim();
    if (i === 0 || this.lines[i - 1].trim() || !(line.startsWith('@') || isComment(line))) return false;
    let directives = false;
    for (let j = i; j < this.lines.length; j++) {
      const text = this.lines[j].trim();
      if (isSeparator(text)) return false;
      if (!text || isComment(text)) continue;
      if (text[0] !== '@') return directives && BODY_METHOD.test(text);
      directives ||= DIRECTIVE.test(text);
    }
    return false;
  }

  private finalize(): void {
    if (!this.current) return;
    const { located } = this.current;
    located.index = this.out.length + 1;
    // Trailing blank lines belong to nobody.
    let end = Math.max(this.at, located.requestLine + 1);
    while (end > located.requestLine + 1 && !this.lines[end - 1]?.trim()) end--;
    located.endLine = end;
    this.out.push(located);
    this.current = null;
    this.resetBody();
  }

  private resetBody(): void {
    this.inBody = false;
    this.hasBody = false;
    this.firstBodyLine = '';
  }

  private separator(line: string): void {
    const meta = line.replace(/^#+/, '').replace(/###$/, '').trim();
    const match = meta.match(/^(name:|depends:|group:|tab:|@group:?)\s*(.*)$/);
    if (!match) {
      const title = meta.replace(/#+$/, '').trim();
      if (title) this.pending.title = title;
      return;
    }
    const value = match[2].trim();
    if (match[1] === 'name:') this.pending.name = value;
    else if (match[1] === 'depends:') this.pending.depends = value;
  }

  private directive(i: number, line: string): number {
    if (line.startsWith('@env.') || line.startsWith('@tab ')) return 1;
    if (DIRECTIVE.test(line)) {
      const [, name, value] = line.match(/^@(\S+)\s*(.*)$/)!;
      // "@auth = x" declares a variable that happens to share a name.
      if (!value.startsWith('=')) return this.apply(i, name, value);
    }
    return 1; // a file variable
  }

  private apply(i: number, name: string, value: string): number {
    if (name === 'mockinit') {
      this.finalize();
      this.touch(i);
      this.pending.isMock = true;
      this.start(this.lines.length, 'MOCKINIT', '@mockinit');
      return 1;
    }
    this.touch(i);
    switch (name) {
      case 'name': this.pending.name = value; break;
      case 'depends': this.pending.depends = value; break;
      case 'mock': this.pending.isMock = true; break;
      case 'load': return this.load(i, value);
    }
    return 1;
  }

  /**
   * Skips inline "@load k=v" settings, "\" continuations, and the block form
   * where "key: value" lines follow a bare @load.
   */
  private load(i: number, value: string): number {
    const block = !value;
    let n = 1;
    while (value.endsWith('\\') && i + n < this.lines.length) {
      value = this.lines[i + n].trim();
      n++;
    }
    for (; block && i + n < this.lines.length; n++) {
      const line = this.lines[i + n].trim();
      if (isSeparator(line) || line.startsWith('@') || METHOD.test(line)) break;
      if (!line || isComment(line)) continue;
      if (!LOAD_PAIR.test(line)) break;
    }
    return n;
  }
}
