import type { HistoryItem, RequestPreview } from '../models/http.models';
import { maskHeaderValues } from './secret-masking';

/** Extract the request preview stored inside a history item's response data. */
export function getRequestPreviewFromHistory(item: HistoryItem): RequestPreview | null {
  const data: any = item?.responseData;
  const preview = data?.requestPreview;
  if (!preview || !preview.method || !preview.url) {
    return null;
  }
  return {
    name: preview.name,
    method: String(preview.method).toUpperCase(),
    url: String(preview.url),
    headers: preview.headers || {},
    body: typeof preview.body === 'string' ? preview.body : undefined,
    sensitiveHeaderKeys: Array.isArray(preview.sensitiveHeaderKeys) ? preview.sensitiveHeaderKeys : [],
  };
}

function maskedHeaders(preview: RequestPreview): Array<[string, string]> {
  return headerLines(maskHeaderValues(preview.headers || {}, preview.sensitiveHeaderKeys || []));
}

/** One entry per header line. Repeated headers are stored joined with newlines. */
export function headerLines(headers: { [key: string]: string } | undefined): Array<[string, string]> {
  return Object.entries(headers ?? {}).flatMap(([name, value]) =>
    String(value).split(/\r?\n/).map((line): [string, string] => [name, line]));
}

/** Build a `.http` file block for a history entry (secrets stay masked). */
export function buildHttpBlockFromHistory(item: HistoryItem): string | null {
  const preview = getRequestPreviewFromHistory(item);
  if (!preview) return null;

  const lines: string[] = [];
  const name = (preview.name || '').trim();
  lines.push(`### ${name || 'Request from history'}`);
  lines.push(`${preview.method} ${preview.url}`);
  for (const [key, value] of maskedHeaders(preview)) {
    lines.push(`${key}: ${value}`);
  }
  if (preview.body) {
    lines.push('');
    lines.push(preview.body);
  }
  return lines.join('\n');
}

/** POSIX single-quote escaping for shell arguments. */
export function shellQuote(value: string): string {
  return `'${value.replace(/'/g, `'\\''`)}'`;
}

/** Build a copy-pasteable curl command for a history entry (secrets stay masked). */
export function buildCurlFromHistory(item: HistoryItem): string | null {
  const preview = getRequestPreviewFromHistory(item);
  if (!preview) return null;

  const parts: string[] = ['curl', '-X', preview.method, shellQuote(preview.url)];
  for (const [key, value] of maskedHeaders(preview)) {
    parts.push('-H', shellQuote(`${key}: ${value}`));
  }
  if (preview.body) {
    // Unlike --data, --data-raw does not read a file when the body starts with @.
    parts.push('--data-raw', shellQuote(preview.body));
  }
  return parts.join(' ');
}
