import { locateRequests } from '../../services/parser/parse-http-file';

export interface RequestBlock {
  from: number;
  to: number;
  /** Start of the request line. */
  line: number;
  index: number;
  method: string;
  isMock: boolean;
  hasDepends: boolean;
  hasLoad: boolean;
}

/**
 * Minimal abstraction over a document for request indexing.
 * Matches the subset of CodeMirror's `Text` / `EditorState.doc` used here.
 */
export interface DocLike {
  readonly lines: number;
  readonly length: number;
  line(n: number): { from: number; to: number; text: string };
}

const cache = new WeakMap<DocLike, RequestBlock[]>();

/**
 * Locates every request in the document. Positions come from the parser that
 * supplies the request list, so `index` always names the same request there.
 * Documents are immutable, so results are kept for as long as they live.
 */
export function computeRequestBlockIndex(doc: DocLike): RequestBlock[] {
  let blocks = cache.get(doc);
  if (!blocks) {
    blocks = locateBlocks(doc);
    cache.set(doc, blocks);
  }
  return blocks;
}

function locateBlocks(doc: DocLike): RequestBlock[] {
  const lines = Array.from({ length: doc.lines }, (_, i) => doc.line(i + 1).text);
  return locateRequests(lines).map(({ request, line, end }, index) => {
    let first = line;
    while (first > 0 && lines[first - 1].trimStart().startsWith('@')) first--;
    return {
      from: doc.line(first + 1).from,
      to: end >= lines.length ? doc.length : doc.line(end + 1).from - 1,
      line: doc.line(line + 1).from,
      index,
      method: request.method,
      isMock: !!request.isMock,
      hasDepends: !!request.depends,
      hasLoad: !!request.loadTest,
    };
  });
}

/**
 * Binary-search `blocks` to find which request index contains `pos`.
 * Returns the 0-based request index or `null` if `pos` falls outside any block.
 */
export function findRequestIndexByPos(blocks: RequestBlock[], pos: number): number | null {
  if (!blocks.length) return null;

  let lo = 0;
  let hi = blocks.length - 1;
  while (lo <= hi) {
    const mid = (lo + hi) >> 1;
    const block = blocks[mid];
    if (pos < block.from) {
      hi = mid - 1;
    } else if (pos > block.to) {
      lo = mid + 1;
    } else {
      return block.index;
    }
  }
  return null;
}

/**
 * Fallback: compute request index at `pos` from block ranges.
 * Used when the cached block index is empty or stale.
 */
export function computeRequestIndexAtPosFallback(
  doc: DocLike,
  pos: number,
  requestCount: number
): number | null {
  const blocks = computeRequestBlockIndex(doc);
  const idx = findRequestIndexByPos(blocks, pos);
  if (idx === null) return null;
  if (idx < 0 || idx >= requestCount) return null;
  return idx;
}
