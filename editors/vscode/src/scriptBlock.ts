// Mirrors frontend/src/app/services/parser/script-block.ts and
// scripthelpers.ScriptBlockLength in Go.

/**
 * Returns how many lines the `< { }`, `> { }` or `> {% %}` block that opens at
 * startIndex spans, or 0 when that line does not open one.
 */
export function scriptLines(lines: string[], startIndex: number): number {
  const first = lines[startIndex].trim();
  if (first[0] !== '<' && first[0] !== '>') return 0;

  const rest = first.slice(1).trim();
  if (!rest && !(lines[startIndex + 1] ?? '').trim().startsWith('{')) return 0;
  if (rest && (!rest.startsWith('{') || rest.startsWith('{{'))) return 0;

  let end = startIndex + 1;
  while (end < lines.length && !lines[end].trim().startsWith('###')) end++;

  const text = lines.slice(startIndex, end).join('\n');
  return text.slice(0, scriptBlockLength(text)).split('\n').length;
}

export function scriptBlockLength(text: string): number {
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
