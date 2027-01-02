import type { AssertionResult, RedirectHop, RequestPreview, ResponseData, TimingBreakdown } from '../../models/http.models';

/** One executed request; mirrors `cli.ResponseResult` in Go. */
export interface RunStep {
  index: number;
  method: string;
  url: string;
  status: number;
  statusText: string;
  headers: Record<string, string> | null;
  body: string;
  responseTime: number;
  timing?: TimingBreakdown;
  size: number;
  error?: string;
  cancelled?: boolean;
  skipped?: boolean;
  statusExpected?: boolean;
  requestName?: string;
  /** Set on a step that ran from another file; its index is then -1. */
  source?: string;
  warnings?: string[];
  redirects?: RedirectHop[];
  request?: RequestPreview;
  assertions?: AssertionResult[];
  isBinary?: boolean;
  contentType?: string;
}

export interface RunResult {
  steps: RunStep[];
  session: Record<string, string>;
}

export function toResponseData(step: RunStep): ResponseData {
  const response: ResponseData = {
    status: step.status,
    statusText: step.statusText || failureLabel(step),
    headers: step.headers ?? {},
    body: step.body || step.error || '',
    responseTime: step.responseTime,
    processedUrl: step.request?.url || step.url,
    requestPreview: {
      name: step.request?.name,
      method: step.request?.method ?? step.method,
      url: step.request?.url ?? step.url,
      headers: step.request?.headers ?? {},
      body: step.request?.body,
    },
  };
  if (step.status) {
    response.timing = step.timing;
    response.size = step.size;
  }
  if (step.error) response.error = step.error;
  if (step.skipped) response.skipped = true;
  if (step.statusExpected) response.statusExpected = true;
  if (step.source) response.source = step.source;
  if (step.cancelled) response.cancelled = true;
  if (step.warnings?.length) response.warnings = step.warnings;
  if (step.redirects?.length) response.redirects = step.redirects;
  if (step.assertions?.length) response.assertions = step.assertions;
  if (step.isBinary) response.isBinary = true;
  if (step.contentType) response.contentType = step.contentType;
  return response;
}

function failureLabel(step: RunStep): string {
  if (step.skipped) return 'Skipped';
  if (step.cancelled) return 'Cancelled';
  return step.error ? 'Request failed' : '';
}

export function isSuccessful(response: ResponseData | undefined | null): boolean {
  // 101 is how a WebSocket that connected reports its status.
  return !!response && !response.error
    && (response.status === 101 || (response.status >= 200 && response.status < 400) || (response.status >= 400 && !!response.statusExpected))
    && !(response.assertions ?? []).some((a) => !a.passed);
}
