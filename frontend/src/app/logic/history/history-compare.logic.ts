import type { ChainEntryPreview, HistoryItem, RequestPreview, ResponsePreview } from '../../models/http.models';

/** An earlier response to the same request, which the current one can be compared with. */
export interface CompareCandidate {
  id: string;
  /** When that run finished; null when the history entry does not say. */
  timestamp: Date | null;
  request: RequestPreview;
  response: ResponsePreview;
}

/**
 * What makes two sent requests "the same request": the name when it has one
 * (so a renamed URL or another environment still matches), otherwise the
 * method and the URL without its query string, which often carries values
 * that change on every run.
 */
export function requestKey(request: Pick<RequestPreview, 'name' | 'method' | 'url'> | null | undefined): string {
  if (!request) return '';
  const name = request.name?.trim();
  if (name) return `name:${name}`;
  const method = String(request.method || '').trim().toUpperCase();
  const url = String(request.url || '').trim().split(/[?#]/)[0].replace(/\/+$/, '');
  return method || url ? `url:${method} ${url}` : '';
}

/** A response that was received, or failed by itself; not one that was never sent. */
function isComparable(response: ResponsePreview | null | undefined): response is ResponsePreview {
  return !!response && !response.skipped && !response.cancelled;
}

/** The step of a stored run that answers the request `key`, if it has one. */
function matchingStep(item: HistoryItem, key: string): { request: RequestPreview; response: ResponsePreview } | null {
  const data = item?.responseData;
  if (!data || data.loadTestMetrics) return null;
  if (data.chainItems?.length) {
    // The last match: a request run twice in one chain counts by its final response.
    for (let i = data.chainItems.length - 1; i >= 0; i--) {
      const step = data.chainItems[i];
      if (requestKey(step.request) === key && isComparable(step.response)) return { request: step.request, response: step.response };
    }
    return null;
  }
  const request: RequestPreview = data.requestPreview ?? { method: item.method, url: item.url, headers: {} };
  return requestKey(request) === key && isComparable(data) ? { request, response: data } : null;
}

/** Two records of one run: history is reloaded from disk, so object identity does not tell. */
export function isSameRun(a: ResponsePreview, b: ResponsePreview): boolean {
  if (a === b) return true;
  return a.status === b.status
    && a.responseTime === b.responseTime
    && (a.body ?? '') === (b.body ?? '')
    && a.headers?.['date'] === b.headers?.['date']
    && a.timing?.total === b.timing?.total;
}

function time(item: HistoryItem): number {
  const at = item?.timestamp instanceof Date ? item.timestamp.getTime() : NaN;
  return Number.isNaN(at) ? 0 : at;
}

/**
 * Earlier responses to the request shown in `current`, newest first. The run
 * on screen is usually in the history too; it is left out.
 */
export function findCompareCandidates(current: ChainEntryPreview | null, history: readonly HistoryItem[] | null | undefined): CompareCandidate[] {
  const key = requestKey(current?.request);
  if (!current || !key || !isComparable(current.response) || !history?.length) return [];

  // Newest first, whatever order the store returned; equal times keep their order.
  const sorted = history.map((item, index) => ({ item, index })).sort((p, q) => time(q.item) - time(p.item) || p.index - q.index);

  const candidates: CompareCandidate[] = [];
  const used = new Set<string>();
  for (const { item, index } of sorted) {
    const step = matchingStep(item, key);
    if (!step) continue;
    if (!candidates.length && !used.size && isSameRun(current.response, step.response)) {
      used.add('current'); // Only the newest match can be the run on screen.
      continue;
    }
    const at = time(item);
    let id = at ? new Date(at).toISOString() : `entry-${index}`;
    while (used.has(id)) id += '+';
    used.add(id);
    candidates.push({ id, timestamp: at ? new Date(at) : null, request: step.request, response: step.response });
  }
  return candidates;
}

/**
 * The run to compare against: the one the user chose while it still exists,
 * otherwise the run immediately before the current one.
 */
export function pickCompareCandidate(candidates: readonly CompareCandidate[], chosenId: string | null): CompareCandidate | null {
  return candidates.find((c) => c.id === chosenId) ?? candidates[0] ?? null;
}

/** "2 minutes ago"-style age of a run, for the list of runs to choose from. */
export function describeAge(timestamp: Date | null, now: Date = new Date()): string {
  if (!timestamp) return 'Earlier run';
  const seconds = Math.max(0, Math.floor((now.getTime() - timestamp.getTime()) / 1000));
  if (seconds < 60) return 'Just now';
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} min ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} h ago`;
  return timestamp.toLocaleDateString();
}
