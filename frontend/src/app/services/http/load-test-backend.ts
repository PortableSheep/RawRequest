import type { LoadTestResults, ActiveRunProgress } from '../../models/http.models';

export type EventsOnFn = (event: string, callback: (payload: any) => void) => () => void;

/** Starts a load test and resolves with its results once the service reports them. */
export function runLoadTest(
  requestId: string,
  start: () => Promise<void>,
  eventsOn: EventsOnFn,
  onProgress?: (progress: ActiveRunProgress) => void,
): Promise<LoadTestResults> {
  return new Promise<LoadTestResults>((resolve, reject) => {
    const unsubscribe: Array<() => void> = [];
    const finish = (settle: () => void) => {
      unsubscribe.splice(0).forEach((stop) => stop());
      settle();
    };
    const listen = (event: string, handler: (payload: any) => void) => {
      unsubscribe.push(eventsOn(event, (payload) => {
        if (payload?.requestId === requestId) handler(payload);
      }));
    };

    listen('loadtest:progress', (payload) => onProgress?.(payload as ActiveRunProgress));
    listen('loadtest:done', (payload) => finish(() => resolve(normalizeResults(payload.results ?? {}))));
    listen('loadtest:error', (payload) => finish(() => reject(new Error(payload.message || 'Load test failed'))));

    start().catch((error) => finish(() => reject(error)));
  });
}

function normalizeResults(r: any): LoadTestResults {
  return {
    totalRequests: r.totalRequests ?? 0,
    successfulRequests: r.successfulRequests ?? 0,
    failedRequests: r.failedRequests ?? 0,
    responseTimes: Array.isArray(r.responseTimes) ? r.responseTimes : [],
    errors: Array.isArray(r.errors) ? r.errors : [],
    failureStatusCounts: r.failureStatusCounts ?? {},
    startTime: r.startTime ?? Date.now(),
    endTime: r.endTime ?? Date.now(),
    cancelled: !!r.cancelled,
    aborted: !!r.aborted,
    abortReason: r.abortReason,
    plannedDurationMs: r.plannedDurationMs ?? null,
    adaptive: r.adaptive,
  };
}
