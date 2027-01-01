import { Request, RequestOptions } from '../../models/http.models';
import { METHODS } from '../../utils/http-file-analysis';
import { parseLoadConfig } from './load-config';
import { extractScript } from './script-block';

// This grammar mirrors internal/cli/parser.go, which executes the file. Both
// are held to testdata/http-corpus; change them together and add a case there.

export interface ParsedHttpFile {
  requests: Request[];
  environments: { [env: string]: { [key: string]: string } };
  variables: { [key: string]: string };
  groups: string[];
  fileDisplayName?: string;
}

const METHOD = new RegExp(`^(${METHODS})\\s+(.+)$`, 'i');
const BODY_METHOD = new RegExp(
  `^(${METHODS})\\s+(https?://|wss?://|grpcs?://|/|\\{\\{|localhost\\b)\\S*(\\s+HTTP/\\S+)?$`
);
const HTTP_VERSION = /\s+HTTP\/\d(\.\d)?$/;
const ENV_VAR = /^@env\.([\w-]+)\.([\w.-]+)\s*(?:=|\s+)\s*(.+)$/;
const GLOBAL_VAR = /^@([\w.-]+)\s*=?\s*(.*)$/;
const ASSIGNMENT = /^@[\w.-]+\s*=/;
const HEADER = /^([A-Za-z0-9!#$%&'*+.^_`|~-]+)\s*:\s*(.*)$/;
const DIRECTIVE =
  /^@(name|depends|group|load|timeout|no-history|no-redirect|no-cookies|no-cookie-jar|insecure|proxy|ca|cert|proto|auth|mock|mockinit|retry|delay|if|skip|expect|save|openapi)(\s|$)/;
const COMMENTED_DIRECTIVE = /^(?:#|\/\/)\s*@(name\s+\S|no-redirect\s*$|no-cookie-jar\s*$)/;
const TOKEN = /(?:\{\{[^}]*\}\}|"[^"]*"|'[^']*'|[^\s"'])+|["']\S*/g;

const isComment = (line: string) => line.startsWith('#') || line.startsWith('//');
const isSeparator = (line: string) => line.trim().startsWith('###');

export function parseHttpFile(content: string): ParsedHttpFile {
  return new HttpFileParser(content.replace(/\r\n/g, '\n').split('\n')).parse();
}

/** A parsed request and the 0-based lines it was read from. */
export interface LocatedRequest {
  request: Request;
  /** The request line. */
  line: number;
  /** The first line that no longer belongs to the request. */
  end: number;
}

/** Same requests in the same order as parseHttpFile, with their positions. */
export function locateRequests(lines: string[]): LocatedRequest[] {
  const parser = new HttpFileParser(lines);
  const { requests } = parser.parse();
  return requests.map((request, i) => ({ request, ...parser.ranges[i] }));
}

class HttpFileParser {
  readonly ranges: Array<{ line: number; end: number }> = [];
  private readonly out: ParsedHttpFile = { requests: [], environments: {}, variables: {}, groups: [] };
  private pending: Partial<Request> = {};
  private current: Request | null = null;
  private inBody = false;
  private body: string[] = [];
  /** Set once the body has text; the first line of it that is no comment. */
  private hasBody = false;
  private firstBodyLine = '';
  private at = 0;
  private startedAt = 0;

  constructor(private readonly lines: string[]) {}

  parse(): ParsedHttpFile {
    while (this.at < this.lines.length) {
      this.at += this.step(this.at);
    }
    this.at = this.lines.length;
    this.finalize();
    const last = this.out.requests[this.out.requests.length - 1];
    if (this.pending.group && last && !last.group) {
      last.group = this.pending.group; // trailing "### group: X"
    }
    return this.out;
  }

  /** Handles the line at i and returns how many lines it consumed. */
  private step(i: number): number {
    const raw = this.lines[i];
    const line = raw.trim();

    if (isSeparator(line)) {
      this.finalize();
      this.separator(line);
      return 1;
    }
    const script = extractScript(this.lines, i);
    if (script.linesConsumed) {
      const target = this.current ?? this.pending;
      target[line[0] === '<' ? 'preScript' : 'postScript'] = script.script;
      return script.linesConsumed;
    }
    if (this.current && this.inBody) {
      return this.bodyLine(i, raw, line);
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
      if (this.current.method !== 'MOCKINIT') return 1;
    }
    if (!this.current) return 1;

    const header = line.match(HEADER);
    if (header) {
      addHeader(this.current.headers, header[1], header[2]);
      return 1;
    }
    this.inBody = true;
    return this.bodyLine(i, raw, line);
  }

  private start(i: number, method: string, target: string): number {
    const request: Request = {
      ...this.pending,
      method,
      url: target.replace(HTTP_VERSION, ''),
      headers: {},
    };
    this.pending = {};
    this.current = request;
    this.startedAt = this.at;
    this.resetBody();

    // Indented lines starting with ? or & continue a long query string.
    let n = 1;
    for (; i + n < this.lines.length && /^[ \t]\s*[?&]/.test(this.lines[i + n]); n++) {
      request.url += this.lines[i + n].trim().replace(HTTP_VERSION, '');
    }
    return n;
  }

  /**
   * Keeps body text verbatim. Only where the text cannot belong to the body
   * (JSON and form bodies never contain bare comments, directives or request
   * lines) are those still interpreted.
   */
  private bodyLine(i: number, raw: string, line: string): number {
    const method = this.current!.method;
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
    this.body.push(raw);
    this.hasBody ||= !!line;
    if (!this.firstBodyLine && !isComment(line)) this.firstBodyLine = line;
    return 1;
  }

  /** Whether the body so far is JSON or form data. */
  private structuredBody(): boolean {
    const { method, headers } = this.current!;
    if (method === 'GRAPHQL' || method === 'MOCKINIT') return false;
    const isForm = Object.entries(headers).some(
      ([k, v]) => k.toLowerCase() === 'content-type' && v.toLowerCase().includes('x-www-form-urlencoded')
    );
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
    const code = this.body.filter((l) => !isComment(l.trim()));
    let body = this.body;
    if (!code.join('').trim()) body = [];
    else if (this.structuredBody()) body = code;

    const text = body.join('\n').trim();
    if (text) this.current.body = text;
    this.out.requests.push(this.current);
    this.ranges.push({ line: this.startedAt, end: this.at });
    this.current = null;
    this.resetBody();
  }

  private resetBody(): void {
    this.inBody = false;
    this.body = [];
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
    else if (match[1] === 'tab:') this.out.fileDisplayName = unquote(value);
    else this.setGroup(value);
  }

  private setGroup(name: string): void {
    this.pending.group = name;
    if (name && !this.out.groups.includes(name)) this.out.groups.push(name);
  }

  private directive(i: number, line: string): number {
    const env = line.match(ENV_VAR);
    if (env) {
      (this.out.environments[env[1]] ??= {})[env[2]] = env[3];
      return 1;
    }
    if (line.startsWith('@env.')) return 1;
    if (line.startsWith('@tab ')) {
      this.out.fileDisplayName = unquote(line.slice(5));
      return 1;
    }
    if (DIRECTIVE.test(line)) {
      const [, name, value] = line.match(/^@(\S+)\s*(.*)$/)!;
      // "@auth = x" declares a variable that happens to share a name.
      if (!value.startsWith('=')) return this.apply(i, name, value);
    }
    const variable = line.match(GLOBAL_VAR);
    if (variable) this.out.variables[variable[1]] = variable[2];
    return 1;
  }

  private apply(i: number, name: string, value: string): number {
    const set = (options: RequestOptions) => {
      this.pending.options = { ...this.pending.options, ...options };
    };
    switch (name) {
      case 'name': this.pending.name = value; break;
      case 'depends': this.pending.depends = value; break;
      case 'group': this.setGroup(value); break;
      case 'timeout': {
        const timeout = parseTimeout(value);
        if (timeout > 0) set({ timeout });
        break;
      }
      case 'no-history': this.pending.noHistory = true; break;
      case 'no-redirect': set({ noRedirect: true }); break;
      case 'no-cookies':
      case 'no-cookie-jar': set({ noCookies: true }); break;
      case 'insecure': set({ insecure: true }); break;
      case 'proxy': set({ proxy: value }); break;
      case 'ca': set({ ca: unquote(value) }); break;
      case 'cert': {
        const [cert, key] = tokenize(value);
        if (cert) set({ cert, key });
        break;
      }
      case 'proto': set({ proto: unquote(value) }); break;
      case 'auth': set({ auth: tokenize(value) }); break;
      case 'retry': this.pending.retry = value; break;
      case 'delay': this.pending.delay = value; break;
      case 'if': this.pending.if = value; break;
      case 'skip': this.pending.skip = true; break;
      case 'expect': this.pending.expect = [...(this.pending.expect ?? []), value]; break;
      case 'save': this.pending.save = value; break;
      case 'openapi': this.pending.openapi = value; break;
      case 'mock': this.pending.isMock = true; break;
      case 'mockinit':
        this.finalize();
        this.start(this.lines.length, 'MOCKINIT', '@mockinit');
        this.current!.isMock = true;
        break;
      case 'load': return this.load(i, value);
    }
    return 1;
  }

  /**
   * Reads inline "@load k=v" settings, "\" continuations, and the block form
   * where "key: value" lines follow a bare @load.
   */
  private load(i: number, value: string): number {
    const block = !value;
    let n = 1;
    while (value.endsWith('\\') && i + n < this.lines.length) {
      value = `${value.slice(0, -1)} ${this.lines[i + n].trim()}`;
      n++;
    }
    let config = { ...this.pending.loadTest, ...parseLoadConfig(value) };
    for (; block && i + n < this.lines.length; n++) {
      const line = this.lines[i + n].trim();
      if (isSeparator(line) || line.startsWith('@') || METHOD.test(line)) break;
      if (!line || isComment(line)) continue;
      const extra = parseLoadConfig(line);
      if (!Object.keys(extra).length) break;
      config = { ...config, ...extra };
    }
    this.pending.loadTest = config;
    return n;
  }
}

/** Joins repeated headers with a newline under the first spelling used. */
function addHeader(headers: { [key: string]: string }, name: string, value: string): void {
  const existing = Object.keys(headers).find((k) => k.toLowerCase() === name.toLowerCase());
  if (existing) headers[existing] += `\n${value}`;
  else headers[name] = value;
}

function tokenize(value: string): string[] {
  return (value.match(TOKEN) ?? []).map((token) => {
    const quote = token.search(/["']/);
    return quote >= 0 && token.length > quote + 1 && token.endsWith(token[quote])
      ? token.slice(0, quote) + token.slice(quote + 1, -1)
      : token;
  });
}

function unquote(value: string): string {
  const text = value.trim();
  return /^(["']).*\1$/.test(text) && text.length > 1 ? text.slice(1, -1).trim() : text;
}

function parseTimeout(value: string): number {
  if (/^\d+$/.test(value)) return parseInt(value, 10);
  const units: Record<string, number> = { ms: 1, s: 1000, m: 60_000, h: 3_600_000 };
  if (!/^(\d+(\.\d+)?(ms|s|m|h))+$/.test(value)) return 0;
  let total = 0;
  for (const [, amount, , unit] of value.matchAll(/(\d+(\.\d+)?)(ms|s|m|h)/g)) {
    total += parseFloat(amount) * units[unit];
  }
  return Math.trunc(total);
}
