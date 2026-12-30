import type { FileTab, HistoryItem, LoadTestMetrics, LoadTestResults, Request, RequestPreview, ResponseData } from '../../models/http.models';

export function buildRequestId(fileId: string, requestIndex: number, nowMs: number): string {
  return `${fileId}-${requestIndex}-${nowMs}`;
}

/**
 * Writes a response into the file that owns the run (by id), not whichever
 * tab is current, so results can't land in the wrong file. No-op if the file
 * was closed mid-run.
 */
export function applyResponseDataForFileId(
  files: FileTab[],
  fileId: string,
  requestIndex: number,
  response: ResponseData
): FileTab[] {
  const index = files.findIndex((f) => f.id === fileId);
  if (index === -1) return files;
  const updatedFiles = [...files];
  const file = updatedFiles[index];
  updatedFiles[index] = {
    ...file,
    responseData: { ...(file.responseData || {}), [requestIndex]: response },
  };
  return updatedFiles;
}

export function buildHistoryItem(params: {
  now: Date;
  method: string;
  fallbackUrl: string;
  response: ResponseData;
}): HistoryItem {
  return {
    timestamp: params.now,
    method: params.method,
    url: params.response.processedUrl || params.fallbackUrl,
    status: params.response.status,
    statusText: params.response.statusText,
    responseTime: params.response.responseTime,
    responseData: params.response
  };
}

/** For errors that stopped the run itself, such as a lost service. */
export function buildFailureResponse(error: unknown, request: Request): ResponseData {
  const message = (error instanceof Error && error.message) || String(error || 'Unknown error');
  return {
    status: 0,
    statusText: 'Request failed',
    headers: {},
    body: message,
    error: message,
    responseTime: 0,
    processedUrl: request.url,
    requestPreview: { name: request.name, method: request.method, url: request.url, headers: { ...request.headers } }
  };
}

export function explainMockServerOffline(response: ResponseData, url: string): ResponseData {
  const message = `Relative URL '${url}' requires a running mock server. Start it with the Mock Server button in the toolbar.`;
  return { ...response, statusText: 'Mock Server Offline', body: message, error: message };
}

/** Keeps the values scripts captured, so later runs can use them. */
export function applySessionVariables(files: FileTab[], fileId: string, session: Record<string, string>): FileTab[] {
  return files.map((file) => (file.id === fileId ? { ...file, sessionVariables: session ?? {} } : file));
}

/** Drops captured values whose variable was edited in the file since. */
export function pruneSessionVariables(before: FileTab, after: FileTab): Record<string, string> {
  const definitions = (file: FileTab, key: string) =>
    JSON.stringify([file.variables?.[key], ...Object.entries(file.environments ?? {}).map(([env, vars]) => [env, vars[key]])]);
  return Object.fromEntries(
    Object.entries(before.sessionVariables ?? {}).filter(([key]) => definitions(before, key) === definitions(after, key))
  );
}

export function buildCancelledResponse(): ResponseData {
  return {
    status: 0,
    statusText: 'Cancelled',
    headers: {},
    body: 'Request was cancelled before completion.',
    cancelled: true,
    responseTime: 0
  };
}

export function decideLoadTestStatusText(results: Pick<LoadTestResults, 'cancelled' | 'aborted'>): string {
  return results.cancelled
    ? 'Load Test Cancelled'
    : results.aborted
      ? 'Load Test Aborted'
      : 'Load Test Complete';
}

export function buildLoadTestSummaryResponse(params: {
  metrics: LoadTestMetrics;
  results: Pick<LoadTestResults, 'startTime' | 'endTime'>;
  statusText: string;
  method: string;
  url: string;
  name?: string;
}): ResponseData {
  const requestPreview: RequestPreview = {
    name: params.name,
    method: params.method + ' (Load Test)',
    url: params.url,
    headers: {}
  };
  return {
    status: 200,
    statusText: params.statusText,
    headers: {},
    body: JSON.stringify(params.metrics, null, 2),
    loadTestMetrics: params.metrics,
    responseTime: params.results.endTime - params.results.startTime,
    requestPreview,
    processedUrl: params.url
  };
}
