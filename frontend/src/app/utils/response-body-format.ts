const TOKEN = /[{}[\],:]|[^\s"{}[\],:]+|"/y;
const SPACE = /\s*/y;

/**
 * Indents JSON without re-encoding it, so large numbers, escapes and
 * duplicate keys stay exactly as the server sent them.
 */
export function indentJson(json: string): string {
  const out: string[] = [];
  let depth = 0;
  let previous = '';
  const newline = () => out.push('\n', '  '.repeat(depth));
  for (let at = 0; at < json.length; ) {
    const token = readToken(json, at);
    if (!token) break;
    at = token.end;
    push(token.text);
  }
  return out.join('');

  function push(token: string): void {
    const closing = token === '}' || token === ']';
    const opened = previous === '{' || previous === '[';
    if (closing) {
      depth--;
      if (!opened) newline();
    } else if (opened || previous === ',') {
      newline();
    }
    out.push(token === ':' ? ': ' : token);
    if (token === '{' || token === '[') depth++;
    previous = token;
  }
}

function readToken(json: string, from: number): { text: string; end: number } | null {
  SPACE.lastIndex = from;
  SPACE.test(json);
  const start = SPACE.lastIndex;
  TOKEN.lastIndex = start;
  if (!TOKEN.test(json)) return null;
  let end = TOKEN.lastIndex;
  if (json[start] === '"') {
    // Scanned by hand: a regular expression runs out of stack on long strings.
    while (end < json.length && json[end] !== '"') end += json[end] === '\\' ? 2 : 1;
    end++;
  }
  return { text: json.slice(start, end), end };
}

export function parseJsonBody(body: string): { value: unknown } | null {
  const trimmed = body.trim();
  if (!trimmed.startsWith('{') && !trimmed.startsWith('[')) return null;
  try {
    return { value: JSON.parse(trimmed) };
  } catch {
    return null;
  }
}

export function formatResponseBody(body: string): string {
  return parseJsonBody(body) ? indentJson(body.trim()) : body;
}
