/**
 * A small JSONPath: $.a.b, a[0], a[-1], a[*].b, ..name, ['odd key'] and
 * [?(@.price > 10)]. The leading $ is optional.
 */
type Step =
  | { kind: 'key'; name: string }
  | { kind: 'index'; index: number }
  | { kind: 'all' }
  | { kind: 'deep'; name: string }
  | { kind: 'where'; path: Step[]; op?: string; value?: unknown };

export interface JsonFilterResult {
  matches: unknown[];
  /** The path can match more than one value. */
  many: boolean;
}

const STEP = /^(?:\.\.([\w$-]+|\*)|\.?\*|\.?\[\s*\*\s*\]|\.?\[\s*(-?\d+)\s*\]|\.?\[\s*(?:'([^']*)'|"([^"]*)")\s*\]|\.?([\w$-]+))/;
const CONDITION = /^@((?:\.[\w$-]+|\[[^\]]*\])*)\s*(?:(===?|!==?|<=|>=|<|>|contains)\s*(.+))?$/;

function parse(expression: string): Step[] {
  let rest = expression.trim().replace(/^\$/, '');
  const steps: Step[] = [];
  while (rest) {
    if (rest.startsWith('[?') || rest.startsWith('.[?')) {
      const from = rest.indexOf('?') + 1;
      const end = closingBracket(rest, from);
      const text = rest.slice(from, end).trim().replace(/^\((.*)\)$/s, '$1').trim();
      const condition = CONDITION.exec(text);
      if (!condition) throw new Error(`Can't read the condition "${text}"`);
      steps.push({ kind: 'where', path: parse(condition[1]), op: condition[2], value: condition[2] ? literal(condition[3]) : undefined });
      rest = rest.slice(end + 1);
      continue;
    }
    const m = STEP.exec(rest);
    if (!m) throw new Error(`Can't read the path at "${rest.slice(0, 20)}"`);
    const key = m[3] ?? m[4] ?? m[5];
    if (m[1]) steps.push({ kind: 'deep', name: m[1] });
    else if (m[2] !== undefined) steps.push({ kind: 'index', index: Number(m[2]) });
    else if (key !== undefined) steps.push({ kind: 'key', name: key });
    else steps.push({ kind: 'all' });
    rest = rest.slice(m[0].length);
  }
  return steps;
}

function closingBracket(text: string, from: number): number {
  let depth = 1;
  let quote = '';
  for (let i = from; i < text.length; i++) {
    const c = text[i];
    if (quote) {
      if (c === quote) quote = '';
    } else if (c === '"' || c === "'") quote = c;
    else if (c === '[') depth++;
    else if (c === ']' && --depth === 0) return i;
  }
  throw new Error('A [ is not closed');
}

function literal(text: string): unknown {
  const quoted = /^'(.*)'$/s.exec(text.trim());
  if (quoted) return quoted[1];
  try {
    return JSON.parse(text);
  } catch {
    return text.trim();
  }
}

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null;
const children = (v: unknown): unknown[] => (isObject(v) ? Object.values(v) : []);
const has = (v: unknown, name: string): v is Record<string, unknown> => isObject(v) && Object.hasOwn(v, name);

function deep(value: unknown, name: string, out: unknown[]): void {
  const pending = [value];
  while (pending.length) {
    const next = pending.pop();
    if (name === '*') out.push(...children(next));
    else if (has(next, name)) out.push(next[name]);
    pending.push(...children(next).reverse());
  }
}

function test(item: unknown, step: Extract<Step, { kind: 'where' }>): boolean {
  const [actual] = select([item], step.path);
  const expected = step.value as never;
  switch (step.op) {
    case undefined: return actual !== undefined && actual !== null && actual !== false;
    case '==': case '===': return actual === expected;
    case '!=': case '!==': return actual !== expected;
    case 'contains': return Array.isArray(actual) ? actual.includes(expected) : String(actual ?? '').toLowerCase().includes(String(expected).toLowerCase());
  }
  if (typeof actual !== typeof expected || actual === null) return false;
  const a = actual as never;
  return step.op === '<' ? a < expected : step.op === '>' ? a > expected : step.op === '<=' ? a <= expected : a >= expected;
}

function select(values: unknown[], steps: Step[]): unknown[] {
  let current = values;
  for (const step of steps) {
    const next: unknown[] = [];
    for (const value of current) {
      if (step.kind === 'key') {
        if (has(value, step.name)) next.push(value[step.name]);
        else if (step.name === 'length' && Array.isArray(value)) next.push(value.length);
      } else if (step.kind === 'index') {
        const item = Array.isArray(value) ? value.at(step.index) : undefined;
        if (item !== undefined) next.push(item);
      } else if (step.kind === 'all') {
        for (const child of children(value)) next.push(child);
      } else if (step.kind === 'deep') {
        deep(value, step.name, next);
      } else {
        next.push(...children(value).filter((item) => test(item, step)));
      }
    }
    current = next;
  }
  return current;
}

/** Throws an Error with a readable message when the path is invalid. */
export function filterJson(value: unknown, expression: string): JsonFilterResult {
  const steps = parse(expression);
  return { matches: select([value], steps), many: steps.some((s) => s.kind === 'all' || s.kind === 'deep' || s.kind === 'where') };
}
