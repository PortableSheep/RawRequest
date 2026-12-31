import type { FileTab, Request } from '../../models/http.models';
import { getActiveEnvNameForFile } from '../request-manager/env-vars';

/** Body of `/v1/run`; mirrors `runPayload` in internal/app/run.go. */
export interface RunPayload {
  id: string;
  fileId: string;
  filePath: string;
  environment: string;
  variables: Record<string, string>;
  environments: Record<string, Record<string, string>>;
  session: Record<string, string>;
  requests: Record<string, unknown>[];
  index: number;
  /** Runs all of these instead of only `index`. */
  indexes?: number[];
  live: boolean;
}

export function isRelativeUrl(url: string | undefined): boolean {
  return !!url && url.startsWith('/');
}

export function isLiveRequest(request: Pick<Request, 'method'>): boolean {
  return /^(WEBSOCKET|WS)$/i.test(request.method);
}

/** Requests that make sense in a run of the whole file. */
export function runnableIndexes(requests: Request[]): number[] {
  return requests.flatMap((r, i) => (r.isMock || r.loadTest || isLiveRequest(r) ? [] : [i]));
}

/** `mockBaseUrl` completes relative URLs while the mock server is running. */
export function buildRunPayload(params: {
  id: string;
  file: FileTab;
  index: number;
  currentEnv: string;
  mockBaseUrl?: string;
  indexes?: number[];
}): RunPayload {
  const { id, file, index, currentEnv, mockBaseUrl, indexes } = params;
  return {
    id,
    fileId: file.id,
    filePath: file.filePath ?? '',
    environment: getActiveEnvNameForFile(file, currentEnv),
    variables: file.variables ?? {},
    environments: file.environments ?? {},
    session: file.sessionVariables ?? {},
    requests: file.requests.map((request) => toWireRequest(request, mockBaseUrl)),
    index,
    ...(indexes ? { indexes } : {}),
    live: !indexes && isLiveRequest(file.requests[index]),
  };
}

function toWireRequest(request: Request, mockBaseUrl?: string): Record<string, unknown> {
  const relative = isRelativeUrl(request.url) && mockBaseUrl;
  return {
    name: request.name,
    method: request.method,
    url: relative ? mockBaseUrl + request.url : request.url,
    headers: request.headers ?? {},
    body: typeof request.body === 'string' ? request.body : undefined,
    preScript: request.preScript,
    postScript: request.postScript,
    depends: request.depends,
    options: request.options ?? {},
  };
}
