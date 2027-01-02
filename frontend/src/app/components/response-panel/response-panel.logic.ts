import { ChainEntryPreview, Request, RequestPreview, ResponseData, ResponsePreview, TimingBreakdown } from '../../models/http.models';
import { toResponsePreview } from '../../services/request-manager/chain-items';

export type EntryTab = 'body' | 'headers' | 'tests' | 'timing' | 'request';

export function getChainItemsForResponsePanel(
  responseData: ResponseData | null,
  request: Request | null
): ChainEntryPreview[] {
  if (responseData?.chainItems?.length) {
    return responseData.chainItems;
  }

  if (!request) {
    const preview = responseData?.requestPreview;
    if (!preview) {
      return [];
    }

    return [
      {
        id: preview.name || preview.url || `${preview.method}-request`,
        label: preview.name || `${preview.method} ${preview.url}`.trim(),
        request: cloneRequestPreview(preview),
        response: responseData ? toResponsePreview(responseData) : null,
        isPrimary: true
      }
    ];
  }

  return [
    {
      id: request.name || request.url || `${request.method}-request`,
      label: request.name || `${request.method} ${request.url}`.trim(),
      request: buildFallbackRequestPreview(request),
      response: responseData ? toResponsePreview(responseData) : null,
      isPrimary: true
    }
  ];
}

export function getPreferredExpandedEntryId(
  entries: ChainEntryPreview[],
  currentExpandedId: string | null,
  resetToLast = false
): string | null {
  if (!entries.length) {
    return null;
  }
  if (!resetToLast && currentExpandedId && entries.some(entry => entry.id === currentExpandedId)) {
    return currentExpandedId;
  }
  return (entries.find(isFailure) ?? entries[entries.length - 1])?.id ?? null;
}

function failedTests({ response }: ChainEntryPreview): number {
  return response?.assertions?.filter((a) => !a.passed).length ?? 0;
}

/** Failed by itself, rather than being skipped after another failure. */
function isFailure({ response }: ChainEntryPreview): boolean {
  return !!response && !response.skipped && !response.cancelled
    && (!!response.error || (response.status >= 400 && !response.statusExpected) || !!response.assertions?.some((a) => !a.passed));
}

export function getStatusClassForEntry(entry: ChainEntryPreview): string {
  if (!entry.response) {
    return 'rr-status rr-status--pending';
  }
  if (entry.response.skipped || entry.response.cancelled) {
    return 'rr-status rr-status--neutral';
  }
  const status = entry.response.status;
  if (failedTests(entry)) {
    return 'rr-status rr-status--error';
  }
  if (status === 101 || (status >= 200 && status < 300) || (status >= 400 && entry.response.statusExpected)) {
    return 'rr-status rr-status--success';
  }
  if (status >= 400 || status === 0) {
    return 'rr-status rr-status--error';
  }
  if (status >= 300 && status < 400) {
    return 'rr-status rr-status--warning';
  }
  return 'rr-status rr-status--neutral';
}

export function getStatusLabelForEntry(entry: ChainEntryPreview): string {
  if (!entry.response) {
    return 'Pending';
  }
  const { status, statusText } = entry.response;
  if (!status) return statusText || 'Failed';
  // Go's status text already starts with the code.
  const label = statusText.startsWith(String(status)) ? statusText : `${status} ${statusText}`.trim();
  const failed = failedTests(entry);
  return failed ? `${label}, ${failed} failed ${failed === 1 ? 'test' : 'tests'}` : label;
}

export function formatBytesForResponsePanel(bytes: number): string {
  if (bytes === 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB'];
  const k = 1024;
  const i = Math.floor(Math.log(bytes) / Math.log(k));
  const size = bytes / Math.pow(k, i);
  return `${size.toFixed(i > 0 ? 1 : 0)} ${units[i]}`;
}

function buildFallbackRequestPreview(request: Request): RequestPreview {
  return {
    name: request.name,
    method: request.method,
    url: request.url,
    headers: { ...request.headers },
    body: typeof request.body === 'string' ? request.body : undefined
  };
}

function cloneRequestPreview(preview: RequestPreview): RequestPreview {
  return {
    name: preview.name,
    method: preview.method,
    url: preview.url,
    headers: { ...preview.headers },
    body: preview.body,
    sensitiveHeaderKeys: preview.sensitiveHeaderKeys ? [...preview.sensitiveHeaderKeys] : undefined,
  };
}

export interface EntryTabInfo {
  id: EntryTab;
  label: string;
  /** Shown next to the label, e.g. the number of headers. */
  badge?: string;
  alert?: boolean;
}

export function tabsForEntry(entry: ChainEntryPreview): EntryTabInfo[] {
  const response = entry.response;
  const assertions = response?.assertions ?? [];
  const failed = assertions.filter((a) => !a.passed).length;
  return [
    { id: 'body', label: 'Body' },
    { id: 'headers', label: 'Headers', badge: String(Object.keys(response?.headers ?? {}).length || '') },
    { id: 'tests', label: 'Tests', badge: assertions.length ? `${assertions.length - failed}/${assertions.length}` : '', alert: failed > 0 },
    { id: 'timing', label: 'Timing' },
    { id: 'request', label: 'Request' },
  ];
}

export interface TimingRow {
  label: string;
  phase: 'dns' | 'tcp' | 'tls' | 'wait' | 'download';
  ms: number;
  /** Position and length as a percentage of the total. */
  start: number;
  width: number;
}

export function timingRows(t: TimingBreakdown): TimingRow[] {
  const wait = t.timeToFirstByte - (t.dnsLookup + t.tcpConnect + t.tlsHandshake);
  const phases: Array<[string, TimingRow['phase'], number]> = [
    ['DNS lookup', 'dns', t.dnsLookup],
    ['Connect', 'tcp', t.tcpConnect],
    ['TLS handshake', 'tls', t.tlsHandshake],
    ['Wait for server', 'wait', Math.max(0, wait)],
    ['Download', 'download', t.contentTransfer],
  ];
  const total = Math.max(t.total, phases.reduce((sum, [, , ms]) => sum + ms, 0), 1);
  let at = 0;
  const rows: TimingRow[] = [];
  for (const [label, phase, ms] of phases) {
    if (ms > 0) rows.push({ label, phase, ms, start: (at / total) * 100, width: (ms / total) * 100 });
    at += ms;
  }
  return rows;
}

/** Kind of rendered preview a body allows, or null. */
export function previewKind(response: ResponsePreview): 'image' | 'html' | null {
  const type = (response.contentType || response.headers?.['content-type'] || '').toLowerCase();
  if (!response.body) return null;
  if (/^image\/(png|jpe?g|gif|webp|avif|bmp|x-icon|vnd\.microsoft\.icon|svg\+xml)/.test(type)) return 'image';
  return !response.isBinary && type.startsWith('text/html') ? 'html' : null;
}

export function encodeBase64(text: string): string {
  const bytes = new TextEncoder().encode(text);
  let binary = '';
  for (let i = 0; i < bytes.length; i += 0x8000) binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(binary);
}
