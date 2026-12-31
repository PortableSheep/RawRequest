export type ExtractScriptResult = { script: string; linesConsumed: number };

const NONE: ExtractScriptResult = { script: '', linesConsumed: 0 };

/**
 * Returns the `< { }`, `> { }` or `> {% %}` block that opens at startIndex.
 * linesConsumed is 0 when the line does not open one.
 */
export function extractScript(lines: string[], startIndex: number): ExtractScriptResult {
  const first = lines[startIndex].trim();
  if (first[0] !== '<' && first[0] !== '>') return NONE;

  const rest = first.slice(1).trim();
  if (!rest && !(lines[startIndex + 1] ?? '').trim().startsWith('{')) return NONE;
  if (rest && (!rest.startsWith('{') || rest.startsWith('{{'))) return NONE;

  let end = startIndex + 1;
  while (end < lines.length && !lines[end].trim().startsWith('###')) end++;

  const text = lines.slice(startIndex, end).join('\n');
  const block = text.slice(0, scriptBlockLength(text));
  return { script: block.trim(), linesConsumed: block.split('\n').length };
}

/** Mirrors scripthelpers.ScriptBlockLength in Go. */
function scriptBlockLength(text: string): number {
  const open = text.indexOf('{');
  if (open < 0) return text.length;
  if (text.startsWith('{%', open)) {
    const end = text.indexOf('%}');
    return end >= 0 ? end + 2 : text.length;
  }

  let depth = 0;
  let last = '{'; // last significant character, to tell regex from division
  for (let i = open; i < text.length; i++) {
    const c = text[i];
    if (c === '{') {
      depth++;
    } else if (c === '}') {
      if (--depth === 0) return i + 1;
    } else if (c === '"' || c === "'" || c === '`') {
      i = skipQuoted(text, i, c);
    } else if (c === '/' && text[i + 1] === '/') {
      while (i + 1 < text.length && text[i + 1] !== '\n') i++;
      continue;
    } else if (c === '/' && text[i + 1] === '*') {
      const end = text.indexOf('*/', i + 2);
      if (end < 0) return text.length;
      i = end + 1;
      continue;
    } else if (c === '/' && '(,=:[!&|?{};+-*%<>~^'.includes(last)) {
      i = skipRegex(text, i);
    }
    if (c !== ' ' && c !== '\t' && c !== '\n') last = c;
  }
  return text.length;
}

function skipQuoted(text: string, start: number, quote: string): number {
  for (let i = start + 1; i < text.length; i++) {
    if (text[i] === '\\') i++;
    else if (text[i] === quote || (text[i] === '\n' && quote !== '`')) return i;
  }
  return text.length;
}

function skipRegex(text: string, start: number): number {
  let inClass = false;
  for (let i = start + 1; i < text.length; i++) {
    const c = text[i];
    if (c === '\\') i++;
    else if (c === '[') inClass = true;
    else if (c === ']') inClass = false;
    else if (c === '\n') return start; // not a regex after all
    else if (c === '/' && !inClass) return i;
  }
  return start;
}
