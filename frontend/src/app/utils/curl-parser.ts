import { escapeDirectiveArg } from './http-text';
import { formatResponseBody } from './response-body-format';

/** Splits a shell command into words, honouring quotes and line continuations. */
export function splitShellWords(command: string): string[] | null {
  const words: string[] = [];
  let word = '';
  let started = false;
  const text = command.replace(/[\\^]\r?\n/g, ' ');
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (/\s/.test(c)) {
      if (started) words.push(word);
      word = '';
      started = false;
      continue;
    }
    started = true;
    if (c === "'" || (c === '$' && text[i + 1] === "'")) {
      const ansi = c === '$';
      let end = i + (ansi ? 2 : 1);
      const from = end;
      while (end < text.length && text[end] !== "'") end += ansi && text[end] === '\\' ? 2 : 1;
      if (end >= text.length) return null;
      word += ansi ? unescapeAnsi(text.slice(from, end)) : text.slice(from, end);
      i = end;
    } else if (c === '"') {
      let end = i + 1;
      while (end < text.length && text[end] !== '"') {
        if (text[end] === '\\' && /["\\$`]/.test(text[end + 1] ?? '')) end++;
        word += text[end++];
      }
      if (end >= text.length) return null;
      i = end;
    } else if (c === '\\' && i + 1 < text.length) {
      word += text[++i];
    } else {
      word += c;
    }
  }
  if (started) words.push(word);
  return words;
}

function unescapeAnsi(value: string): string {
  const named: Record<string, string> = { n: '\n', r: '\r', t: '\t', b: '\b', f: '\f', v: '\v', a: '\x07', e: '\x1b' };
  return value.replace(/\\(u[0-9a-fA-F]{1,4}|x[0-9a-fA-F]{1,2}|[\s\S])/g, (_, code: string) => {
    if (code.length > 1) return String.fromCharCode(parseInt(code.slice(1), 16));
    return named[code] ?? code;
  });
}

interface CurlRequest {
  method?: string;
  url: string;
  headers: Array<[string, string]>;
  data: string[];
  form: string[];
  directives: string[];
  asQuery: boolean;
}

/** Options that take a value but have no meaning in a request file. */
const IGNORED_WITH_VALUE = new Set([
  '-o', '--output', '-w', '--write-out', '-c', '--cookie-jar', '--retry', '--retry-delay', '--resolve', '--ciphers',
  '--limit-rate', '--max-redirs', '--interface', '-D', '--dump-header', '-K', '--config', '--connect-to', '-T', '--upload-file',
]);

function readOptions(words: string[]): CurlRequest {
  const out: CurlRequest = { url: '', headers: [], data: [], form: [], directives: [], asQuery: false };
  let certificate = '';
  let key = '';
  for (let i = 0; i < words.length; i++) {
    let name = words[i];
    let attached: string | undefined;
    if (/^--[^=]+=/.test(name)) {
      attached = name.slice(name.indexOf('=') + 1);
      name = name.slice(0, name.indexOf('='));
    } else if (/^-[XHdFuAebxmo]./.test(name)) {
      attached = name.slice(2);
      name = name.slice(0, 2);
    }
    const value = (): string => attached ?? words[++i] ?? '';
    const header = (key: string, v: string) => out.headers.push([key, v]);
    switch (name) {
      case '-X': case '--request': out.method = value().toUpperCase(); break;
      case '--url': out.url = value(); break;
      case '-H': case '--header': {
        const line = value();
        const colon = line.indexOf(':');
        if (colon > 0 && line.slice(colon + 1).trim()) header(line.slice(0, colon).trim(), line.slice(colon + 1).trim());
        break;
      }
      case '-d': case '--data': case '--data-ascii': case '--data-binary': case '--data-raw': {
        const data = value();
        out.data.push(name !== '--data-raw' && data.startsWith('@') ? `< ${data.slice(1)}` : data);
        break;
      }
      case '--data-urlencode': out.data.push(encodeData(value())); break;
      case '--json':
        out.data.push(value());
        header('Content-Type', 'application/json');
        header('Accept', 'application/json');
        break;
      case '-F': case '--form': case '--form-string': out.form.push(value()); break;
      case '-u': case '--user': {
        const [user, ...password] = value().split(':');
        out.directives.push(`@auth basic ${escapeDirectiveArg(user)} ${escapeDirectiveArg(password.join(':'))}`);
        break;
      }
      case '--digest':
        out.directives = out.directives.map((d) => d.replace('@auth basic', '@auth digest'));
        break;
      case '-A': case '--user-agent': header('User-Agent', value()); break;
      case '-e': case '--referer': header('Referer', value()); break;
      case '-b': case '--cookie': {
        const cookie = value();
        if (cookie.includes('=')) header('Cookie', cookie);
        break;
      }
      case '-x': case '--proxy': out.directives.push(`@proxy ${value()}`); break;
      case '-k': case '--insecure': out.directives.push('@insecure'); break;
      case '-m': case '--max-time': out.directives.push(`@timeout ${Math.round(Number(value()) * 1000) || 30000}`); break;
      case '--cacert': out.directives.push(`@ca ${value()}`); break;
      case '-E': case '--cert': certificate = value(); break;
      case '--key': key = value(); break;
      case '-G': case '--get': out.asQuery = true; break;
      case '-I': case '--head': out.method ??= 'HEAD'; break;
      default:
        if (IGNORED_WITH_VALUE.has(name)) value();
        else if (!name.startsWith('-') && !out.url) out.url = name;
    }
  }
  if (certificate) out.directives.push(`@cert ${escapeDirectiveArg(certificate)} ${escapeDirectiveArg(key || certificate)}`);
  return out;
}

function encodeData(value: string): string {
  const equals = value.indexOf('=');
  return equals < 0 ? encodeURIComponent(value) : `${value.slice(0, equals + 1).replace(/^=/, '')}${encodeURIComponent(value.slice(equals + 1))}`;
}

const BOUNDARY = 'rawrequest-form';

function multipartBody(fields: string[]): string {
  const parts = fields.map((field) => {
    const equals = field.indexOf('=');
    const name = field.slice(0, equals);
    const [value, ...attributes] = field.slice(equals + 1).split(';');
    const type = attributes.find((a) => a.trim().startsWith('type='))?.trim().slice(5);
    const isFile = value.startsWith('@');
    const file = value.slice(1);
    const fileName = isFile ? `; filename="${file.split(/[\\/]/).pop()}"` : '';
    return `--${BOUNDARY}\nContent-Disposition: form-data; name="${name}"${fileName}\n${type ? `Content-Type: ${type}\n` : ''}\n${isFile ? `< ${file}` : value}\n`;
  });
  return `${parts.join('')}--${BOUNDARY}--`;
}

/** Converts a curl command into a request block, or null if it is not one. */
export function curlToHttp(command: string): string | null {
  const text = command.trim().replace(/^\$\s+/, '');
  if (!/^curl(\.exe)?\s/i.test(text)) return null;
  const words = splitShellWords(text);
  if (!words) return null;
  const pipe = words.findIndex((w) => w === '|' || w === '>' || w === '&&' || w === ';');
  const curl = readOptions(words.slice(1, pipe < 0 ? undefined : pipe));
  if (!curl.url) return null;

  let url = /^[a-z][\w+.-]*:\/\//i.test(curl.url) || curl.url.startsWith('{{') ? curl.url : `http://${curl.url}`;
  url = url.replace(/ /g, '%20');
  let body = curl.data.join('&');
  if (curl.asQuery && body) {
    url += (url.includes('?') ? '&' : '?') + body;
    body = '';
  }
  const headers = new Map<string, [string, string]>();
  const repeated: Array<[string, string]> = [];
  for (const entry of curl.headers) {
    const id = entry[0].toLowerCase();
    if (id === 'content-length' || (id === 'content-type' && curl.form.length)) continue;
    if (id === 'cookie' && headers.has(id)) headers.get(id)![1] += `; ${entry[1]}`;
    else if (headers.has(id) && id !== 'content-type' && id !== 'accept') repeated.push(entry);
    else headers.set(id, [...entry]);
  }
  if (curl.form.length) {
    body = multipartBody(curl.form);
    headers.set('content-type', ['Content-Type', `multipart/form-data; boundary=${BOUNDARY}`]);
  } else if (body && !headers.has('content-type')) {
    headers.set('content-type', ['Content-Type', 'application/x-www-form-urlencoded']);
  }
  const method = curl.method ?? (body ? 'POST' : 'GET');
  return [
    `### ${method} ${requestTitle(url)}`,
    ...curl.directives,
    `${method} ${url}`,
    ...[...headers.values(), ...repeated].map(([k, v]) => `${k}: ${v}`),
    ...(body ? ['', formatResponseBody(body)] : []),
  ].join('\n');
}

function requestTitle(url: string): string {
  const path = url.replace(/^[a-z][\w+.-]*:\/\/[^/?#]*/i, '').replace(/[?#].*$/, '');
  return path || '/';
}
