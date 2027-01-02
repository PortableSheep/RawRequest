export const METHODS = 'GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS|TRACE|CONNECT|GRAPHQL|WEBSOCKET|WS|GRPC';
export const METHOD_LINE_REGEX = new RegExp(`^(${METHODS})\\s+`, 'i');
export const DEPENDS_LINE_REGEX = /^@depends\s+/i;
export const LOAD_LINE_REGEX = /^@load\s+/i;
export const MOCK_LINE_REGEX = /^@mock\s*/i;
export const ANNOTATION_LINE_REGEX =
  /^@(name|depends|group|load|timeout|no-history|no-redirect|no-cookies|no-cookie-jar|insecure|proxy|ca|cert|proto|auth|mockinit|mock|tab|retry|delay|if|skip|expect|save|openapi)(\s+|$)/i;

export const PLACEHOLDER_REGEX = /\{\{([^}]+)\}\}/g;
export const SECRET_PLACEHOLDER_REGEX = /^secret:(.+)$/;
export const EXTERNAL_SECRET_SCHEME_REGEX = /^(op|doppler|aws|vault|custom):\/\//;
export const ENV_PLACEHOLDER_REGEX = /^env\.([^.]+)\.(.+)$/;
// A response reference: by position (request1.response…) or by @name (login.response…).
// A name is whatever follows @name, so it may hold dots, dashes and other characters.
export const REQUEST_REF_PLACEHOLDER_REGEX = /^([^\s{}]+?)\.(response\.(body|status|headers|json|timing|size).*)/;

export interface PlaceholderMatch {
  raw: string;
  inner: string;
  start: number;
  end: number;
}

export function isMethodLine(text: string): boolean {
  return METHOD_LINE_REGEX.test(text.trimStart());
}

export function isSeparatorLine(text: string): boolean {
  // Rows of hashes are drawn as dividers around a title, not as sections:
  //   ### ########################
  const trimmed = text.trim();
  return trimmed === '###' || (trimmed.startsWith('###') && /[^#\s]/.test(trimmed));
}

export function extractPlaceholders(text: string): PlaceholderMatch[] {
  const matches: PlaceholderMatch[] = [];
  let match: RegExpExecArray | null;
  PLACEHOLDER_REGEX.lastIndex = 0;
  while ((match = PLACEHOLDER_REGEX.exec(text)) !== null) {
    matches.push({
      raw: match[0],
      inner: match[1].trim(),
      start: match.index,
      end: match.index + match[0].length
    });
  }
  return matches;
}

export function isExternalSecretReference(key: string): boolean {
  return EXTERNAL_SECRET_SCHEME_REGEX.test(key.trim());
}

export function extractMethodFromLine(text: string): string | null {
  const match = text.trimStart().match(METHOD_LINE_REGEX);
  return match ? match[1].toUpperCase() : null;
}

export function extractDependsTarget(line: string): { target: string; start: number; end: number } | null {
  const trimmedStartIndex = line.length - line.trimStart().length;
  const trimmed = line.trimStart();
  if (!DEPENDS_LINE_REGEX.test(trimmed)) {
    return null;
  }

  const dependsIndexInTrimmed = trimmed.toLowerCase().indexOf('@depends');
  const afterDepends = trimmed.slice(dependsIndexInTrimmed + '@depends'.length);
  const leadingSpaces = afterDepends.match(/^\s*/)?.[0].length ?? 0;
  const target = afterDepends.slice(leadingSpaces).trimEnd();
  if (!target) {
    return null;
  }

  const start = trimmedStartIndex + dependsIndexInTrimmed + '@depends'.length + leadingSpaces;
  const end = start + target.length;
  return { target, start, end };
}

export function extractSetVarKeys(script: string): Set<string> {
  const keys = new Set<string>();
  if (!script) return keys;

  const rx = /\bsetVar\s*\(\s*(['"])([^'"\\]+)\1/g;
  let match: RegExpExecArray | null;
  while ((match = rx.exec(script)) !== null) {
    if (isInJsLineComment(script, match.index)) {
      continue;
    }
    const key = match[2].trim();
    if (key) keys.add(key);
  }
  return keys;
}

function isInJsLineComment(text: string, index: number): boolean {
  // Detect whether `index` is inside a `// ...` comment, accounting for strings.
  // This is a best-effort heuristic for editor features (autocomplete/diagnostics).
  const lineStart = text.lastIndexOf('\n', index - 1) + 1;
  let inSingle = false;
  let inDouble = false;
  let inTemplate = false;
  let escaped = false;

  for (let i = lineStart; i < index; i++) {
    const ch = text[i];
    const next = i + 1 < index ? text[i + 1] : '';

    if (escaped) {
      escaped = false;
      continue;
    }
    if (ch === '\\') {
      escaped = true;
      continue;
    }

    if (inSingle) {
      if (ch === "'") inSingle = false;
      continue;
    }
    if (inDouble) {
      if (ch === '"') inDouble = false;
      continue;
    }
    if (inTemplate) {
      if (ch === '`') inTemplate = false;
      continue;
    }

    if (ch === "'") {
      inSingle = true;
      continue;
    }
    if (ch === '"') {
      inDouble = true;
      continue;
    }
    if (ch === '`') {
      inTemplate = true;
      continue;
    }

    if (ch === '/' && next === '/') {
      return true;
    }
  }

  return false;
}
